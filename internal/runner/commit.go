package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/duration"
	"github.com/matchory/reboot-orchestrator/internal/fleetlock"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/host"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

// commit runs §7.4 steps 8–11: fleet lock, drains, announce, stop, reboot.
// Whatever fails after the lock or a drain undoes them before returning.
func (r *Runner) commit(ctx context.Context, rn *run, cfg config.Config, drains, stops []hook.Hook) (stepResult, Report) {
	st := rn.st
	// Read up front so a bad read fails before anything changes.
	bootID, err := host.CurrentBootID(r.Paths)
	if err != nil {
		return stop, Report{Failed, "reading boot id: " + err.Error()}
	}
	prevReboot, err := st.LastReboot()
	if err != nil {
		return stop, Report{Failed, "reading last reboot time: " + err.Error()}
	}
	prevCounter, err := st.ConsecutiveUnsuccessful()
	if err != nil {
		prevCounter = 0 // as updateCounter does
	}
	prevBootID, err := st.BootID()
	if err != nil {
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
			r.log().Error("keeping the fleet lock: the host is not back in steady state", "reason", strings.Join(problems, "; "))
			return
		}
		r.releaseLock(actx, st)
	}

	if r.FleetLock != nil {
		if err := r.FleetLock.PreReboot(ctx); err != nil {
			// A lost answer may have left the lock taken; releasing one not held is harmless.
			if err := r.FleetLock.SteadyState(context.WithoutCancel(ctx)); err != nil {
				r.log().Error("releasing fleet lock after a failed acquire", "err", err)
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
		spec := x.Spec(h, "start", h.ExecStart, cfg.Timeouts.Drain)
		// Resolves User=/Group= before the record exists, so a bad user never
		// leaves a restore pending for a drain that did not run.
		reasonFile, err := x.PrepareReason(spec.Unit, h.User, h.Group)
		if err != nil {
			abort(nil)
			return stop, Report{Failed, fmt.Sprintf("drain %s: %v", h.Name, err)}
		}
		rec := state.DrainRecord{Hook: h.Name, Seq: i, Restore: x.Spec(h, "restore", h.ExecRestore, cfg.Timeouts.Drain)}
		if err := st.AddDrain(rec); err != nil {
			abort(nil)
			return stop, Report{Failed, fmt.Sprintf("drain %s: recording: %v", h.Name, err)}
		}
		// A failed restore keeps its record, so it is retried after boot.
		restores = append(restores, func(ctx context.Context) error {
			err := r.exec().Restore(ctx, st, rec)
			if err != nil {
				r.log().Error("restore failed", "hook", h.Name, "err", err)
			}
			return err
		})
		if res, rep := r.runDrain(ctx, h, spec, reasonFile); res != proceed {
			abort(nil)
			return res, rep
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
			abort(r.restart(ctx, stopped))
			return stop, Report{Failed, "stop failed: " + err.Error()}
		}
	}

	refuse := func(reason string) (stepResult, Report) {
		r.undoRebootRecords(st, prevReboot, prevCounter, prevBootID)
		abort(r.restart(ctx, stopped))
		return stop, Report{Failed, reason}
	}
	if err := st.SetBootID(bootID); err != nil {
		return refuse("recording boot id: " + err.Error())
	}
	if err := st.SetLastReboot(r.Clock.Now().Unix()); err != nil {
		return refuse("recording reboot time: " + err.Error())
	}
	if err := st.SetConsecutiveUnsuccessful(0); err != nil {
		return refuse("resetting unsuccessful runs counter: " + err.Error())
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
	r.writeMetrics(cfg, st, Report{Rebooting, "rebooting now"})
	if err := r.Sys.Reboot(ctx); err != nil {
		return refuse("reboot refused: " + err.Error())
	}
	return stop, Report{Rebooting, "rebooting now"}
}

func (r *Runner) runDrain(ctx context.Context, h hook.Hook, spec sysd.ExecSpec, reasonFile string) (stepResult, Report) {
	x := r.exec()
	res, err := r.Sys.RunTransient(ctx, spec)
	if err != nil {
		return stop, Report{Failed, fmt.Sprintf("drain %s: %v", h.Name, err)}
	}
	switch {
	case res.TimedOut:
		return stop, Report{Failed, x.Reason(string(hook.Drain), h.Name, reasonFile, "killed after "+duration.Seconds(spec.Timeout))}
	case res.ExitCode == 75:
		return tempFail, Report{Blocked, x.Reason(string(hook.Drain), h.Name, reasonFile, "exited 75")}
	case res.ExitCode != 0:
		return stop, Report{Failed, x.Reason(string(hook.Drain), h.Name, reasonFile, fmt.Sprintf("exited %d", res.ExitCode))}
	}
	return proceed, Report{}
}

// restart starts the units the stop batch stopped, even when the run is being
// cancelled.
func (r *Runner) restart(ctx context.Context, units []string) error {
	err := r.Sys.StartUnits(context.WithoutCancel(ctx), units)
	if err != nil {
		r.log().Error("restarting stopped units", "err", err)
	}
	return err
}

// releaseLock keeps the lock record when the release fails: the lock is still held.
func (r *Runner) releaseLock(ctx context.Context, st *state.Store) {
	if err := r.FleetLock.SteadyState(ctx); err != nil {
		r.log().Error("releasing fleet lock", "err", err)
		return
	}
	if err := st.ClearLockHeld(); err != nil {
		r.log().Error("clearing fleet lock record", "err", err)
	}
}

func (r *Runner) undoRebootRecords(st *state.Store, prevReboot int64, prevCounter int, prevBootID string) {
	var err error
	if prevBootID == "" {
		err = st.ClearBootID()
	} else {
		err = st.SetBootID(prevBootID)
	}
	if err != nil {
		r.log().Error("restoring recorded boot id", "err", err)
	}
	if prevReboot == 0 {
		err = st.ClearLastReboot()
	} else {
		err = st.SetLastReboot(prevReboot)
	}
	if err != nil {
		r.log().Error("restoring last reboot time", "err", err)
	}
	if err := st.SetConsecutiveUnsuccessful(prevCounter); err != nil {
		r.log().Error("restoring unsuccessful runs counter", "err", err)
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
