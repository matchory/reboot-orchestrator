package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/fleetlock"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/host"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

// commit takes the fleet lock, runs the drains, announces, stops the stop
// units and reboots.
// Whatever fails after the lock or a drain undoes them before returning.
func (r *Runner) commit(ctx context.Context, rn *run, cfg config.Config, drains, stops []hook.Hook) (stepResult, Report) {
	st := rn.st
	// Read up front so a bad read fails before anything changes.
	bootID, err := host.CurrentBootID(r.Paths)
	if err != nil {
		return stop, Report{Failed, "reading boot id: " + err.Error()}
	}
	var prev state.RebootRecord
	if prev.LastReboot, err = st.LastReboot(); err != nil {
		return stop, Report{Failed, "reading last reboot time: " + err.Error()}
	}
	if prev.Unsuccessful, err = st.ConsecutiveUnsuccessful(); err != nil {
		prev.Unsuccessful = 0 // as updateCounter does
	}
	if prev.BootID, err = st.BootID(); err != nil {
		return stop, Report{Failed, "reading recorded boot id: " + err.Error()}
	}

	var restores []func(context.Context) error
	lockTaken := false
	// abort restores the drains, most recent first, and releases the fleet
	// lock only when the host is back as the run found it (restartErr says
	// whether the stopped units came back); otherwise the lock stays held, as
	// after a failed health check. It must finish even when the run is being
	// cancelled.
	abort := func(restartErr error) {
		actx := context.WithoutCancel(ctx)
		var problems []string
		if restartErr != nil {
			problems = append(problems, "restarting stopped units: "+restartErr.Error())
		}
		for _, restore := range slices.Backward(restores) {
			if err := restore(actx); err != nil {
				problems = append(problems, err.Error())
			}
		}
		if !lockTaken {
			return
		}
		if len(problems) == 0 {
			if left, err := st.Drains(); err != nil {
				problems = append(problems, "reading drain records: "+err.Error())
			} else if len(left) > 0 {
				problems = append(problems, "drain records remain")
			}
		}
		if len(problems) > 0 {
			r.Log.Error("keeping the fleet lock: the host is not back in steady state", "reason", strings.Join(problems, "; "))
			return
		}
		r.releaseLock(actx, st)
	}

	if r.FleetLock != nil {
		if err := r.FleetLock.PreReboot(ctx); err != nil {
			// A lost answer may have left the lock taken; releasing one not held is harmless.
			if err := r.FleetLock.SteadyState(context.WithoutCancel(ctx)); err != nil {
				r.Log.Error("releasing fleet lock after a failed acquire", "err", err)
			}
			return tempFail, Report{Blocked, "fleet lock: " + lockReason(err)}
		}
		lockTaken = true
		if err := st.SetLockHeld(r.Clock.Now().Unix()); err != nil {
			abort(nil)
			return stop, Report{Failed, "recording fleet lock: " + err.Error()}
		}
	}

	for i, h := range drains {
		x := r.exec()
		// Resolves User=/Group= before the record exists, so a bad user never
		// leaves a restore pending for a drain that did not run.
		a, err := x.Prepare(h, "start")
		if err != nil {
			abort(nil)
			return stop, Report{Failed, fmt.Sprintf("drain %s: %v", h.Name, err)}
		}
		rec := state.DrainRecord{Hook: h.Name, Seq: i, Restore: x.Spec(h, "restore")}
		if err := st.AddDrain(rec); err != nil {
			abort(nil)
			return stop, Report{Failed, fmt.Sprintf("drain %s: recording: %v", h.Name, err)}
		}
		// A failed restore keeps its record, so it is retried after boot.
		restores = append(restores, func(ctx context.Context) error {
			err := r.exec().Restore(ctx, st, rec)
			if err != nil {
				r.Log.Error("restore failed", "hook", h.Name, "err", err)
			}
			return err
		})
		res, err := a.Run(ctx)
		switch {
		case err != nil:
			abort(nil)
			return stop, Report{Failed, fmt.Sprintf("drain %s: %v", h.Name, err)}
		case res.Temporary:
			abort(nil)
			return tempFail, Report{Blocked, res.Reason}
		case !res.OK:
			abort(nil)
			return stop, Report{Failed, res.Reason}
		}
	}

	if err := st.SetAnnounced(r.Clock.Now().Unix()); err != nil {
		abort(nil)
		return stop, Report{Failed, "recording announce: " + err.Error()}
	}
	r.writeMetrics(cfg, st, Report{Announced, "gates passed"})
	if err := r.Clock.Sleep(ctx, cfg.PreRebootDelay); err != nil {
		abort(nil)
		return stop, Report{Failed, "interrupted: " + err.Error()}
	}

	var stopped []string
	if units := stopUnits(stops); len(units) > 0 {
		stopped, err = r.Sys.StopBatch(ctx, units)
		if err != nil {
			abort(r.restart(ctx, cfg, stopped))
			return stop, Report{Failed, "stop failed: " + err.Error()}
		}
	}

	refuse := func(reason string) (stepResult, Report) {
		abort(r.restart(ctx, cfg, stopped))
		return stop, Report{Failed, reason}
	}
	inhibitors, err := r.Sys.Inhibitors(ctx)
	if err != nil {
		return refuse("reboot refused: listing shutdown inhibitors: " + err.Error())
	}
	for _, i := range inhibitors {
		if sysd.BlocksShutdown(i) {
			return refuse(fmt.Sprintf("reboot refused: inhibitor %s: %s", i.Who, i.Why))
		}
	}
	// Once written, these records must be undone unless the reboot happens.
	undo := func(reason string) (stepResult, Report) {
		if err := st.SetRebootRecord(prev); err != nil {
			r.Log.Error("restoring the reboot records", "err", err)
		}
		return refuse(reason)
	}
	if err := st.SetRebootRecord(state.RebootRecord{BootID: bootID, LastReboot: r.Clock.Now().Unix()}); err != nil {
		return undo("recording the reboot: " + err.Error())
	}
	r.writeMetrics(cfg, st, Report{Rebooting, "rebooting now"})
	if err := r.Sys.Reboot(ctx); err != nil {
		// logind may answer with an error, or not at all, after accepting the
		// reboot. Undoing then would restart units and release the lock on a
		// host going down, so only a confirmed "not shutting down" undoes.
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownStateTimeout)
		down, serr := r.Sys.ShuttingDown(sctx)
		cancel()
		switch {
		case serr != nil:
			r.Log.Error("keeping the fleet lock, the drains and the stopped units: the reboot may be under way",
				"reboot_err", err, "err", serr)
			return stop, Report{Failed, fmt.Sprintf("reboot call returned: %v; %v", err, serr)}
		case down:
			return stop, Report{Rebooting, fmt.Sprintf("rebooting (reboot call returned: %v)", err)}
		}
		return undo("reboot refused: " + err.Error())
	}
	return stop, Report{Rebooting, "rebooting now"}
}

// shutdownStateTimeout bounds the shutdown-state read after a failed Reboot
// call; a var so tests can shorten it.
var shutdownStateTimeout = 30 * time.Second

// restart starts the units the stop batch stopped, even when the run is being
// cancelled. A start job that never finishes must not hold up the restores,
// so the wait gives up after the drain timeout and counts as not restarted.
func (r *Runner) restart(ctx context.Context, cfg config.Config, units []string) error {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.Timeouts.Drain)
	defer cancel()
	err := r.Sys.StartUnits(rctx, units)
	if err != nil {
		r.Log.Error("restarting stopped units", "err", err)
	}
	return err
}

// releaseLock keeps the lock record when the release fails: the lock is still held.
func (r *Runner) releaseLock(ctx context.Context, st *state.Store) {
	if err := r.FleetLock.SteadyState(ctx); err != nil {
		r.Log.Error("releasing fleet lock", "err", err)
		return
	}
	if err := st.ClearLockHeld(); err != nil {
		r.Log.Error("clearing fleet lock record", "err", err)
	}
}

// lockReason keeps URLs out of the reason, which becomes a metric label.
func lockReason(err error) string {
	var fe *fleetlock.Error
	if !errors.As(err, &fe) {
		for inner := errors.Unwrap(err); inner != nil; inner = errors.Unwrap(err) {
			err = inner
		}
		return err.Error()
	}
	if fe.Kind != "" {
		return fe.Kind
	}
	return fmt.Sprintf("HTTP %d", fe.Status)
}

// stopUnits is every stop hook's unit, target members included, once each.
func stopUnits(stops []hook.Hook) []string {
	var units []string
	for _, h := range stops {
		units = append(units, h.Unit)
	}
	slices.Sort(units)
	return slices.Compact(units)
}
