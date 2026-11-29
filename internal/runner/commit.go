package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/fleetlock"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

// commit runs §7.4 steps 8–11: fleet lock, drains, announce, stop, reboot.
// Whatever fails after the lock or a drain undoes them before returning.
func (r *Runner) commit(ctx context.Context, rn *run, cfg config.Config, drains, stops []hook.Hook) (stepResult, Report) {
	st := rn.st
	// Read up front so a bad read fails before anything changes.
	bootID, err := r.currentBootID()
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

	var undo []func(context.Context)
	// The undo must finish even when the run is being cancelled.
	abort := func() {
		actx := context.WithoutCancel(ctx)
		for _, u := range slices.Backward(undo) {
			u(actx)
		}
	}

	if r.FleetLock != nil {
		if err := r.FleetLock.PreReboot(ctx); err != nil {
			// A lost answer may have left the lock taken; releasing one not held is harmless.
			if err := r.FleetLock.SteadyState(context.WithoutCancel(ctx)); err != nil {
				r.log().Error("releasing fleet lock after a failed acquire", "err", err)
			}
			return tempFail, Report{Blocked, "fleet lock: " + lockReason(err)}
		}
		undo = append(undo, func(ctx context.Context) { r.releaseLock(ctx, st) })
		if err := st.SetLockHeld(r.Clock.Now().Unix()); err != nil {
			abort()
			return stop, Report{Failed, "recording fleet lock: " + err.Error()}
		}
	}

	for i, h := range drains {
		restore := r.hookSpec(h, "restore", h.ExecRestore, cfg.Timeouts.Drain)
		if err := st.AddDrain(state.DrainRecord{Hook: h.Name, Seq: i, Restore: restore}); err != nil {
			abort()
			return stop, Report{Failed, fmt.Sprintf("drain %s: recording: %v", h.Name, err)}
		}
		undo = append(undo, func(ctx context.Context) { r.restoreDrain(ctx, st, h.Name, restore) })
		if res, rep := r.runDrain(ctx, cfg, h); res != proceed {
			abort()
			return res, rep
		}
	}

	if err := st.SetAnnounced(r.Clock.Now().Unix()); err != nil {
		abort()
		return stop, Report{Failed, "recording announce: " + err.Error()}
	}
	r.writeMetrics(cfg, st, Report{Announced, "gates passed"})
	if err := r.Clock.Sleep(ctx, cfg.PreRebootDelay); err != nil {
		abort()
		return stop, Report{Failed, "interrupted: " + err.Error()}
	}

	var stopped []string
	if units := stopUnits(stops); len(units) > 0 {
		stopped, err = r.Sys.StopBatch(ctx, units)
		if err != nil {
			r.Sys.StartUnits(context.WithoutCancel(ctx), stopped)
			abort()
			return stop, Report{Failed, "stop failed: " + err.Error()}
		}
	}

	refuse := func(reason string) (stepResult, Report) {
		r.undoRebootRecords(st, prevReboot, prevCounter, prevBootID)
		r.Sys.StartUnits(context.WithoutCancel(ctx), stopped)
		abort()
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

func (r *Runner) runDrain(ctx context.Context, cfg config.Config, h hook.Hook) (stepResult, Report) {
	spec := r.hookSpec(h, "start", h.ExecStart, cfg.Timeouts.Drain)
	reasonFile, err := r.prepareReason(spec.Unit, h.User, h.Group)
	if err != nil {
		return stop, Report{Failed, fmt.Sprintf("drain %s: %v", h.Name, err)}
	}
	res, err := r.Sys.RunTransient(ctx, spec)
	if err != nil {
		return stop, Report{Failed, fmt.Sprintf("drain %s: %v", h.Name, err)}
	}
	switch {
	case res.TimedOut:
		return stop, Report{Failed, r.hookReason(hook.Drain, h.Name, reasonFile, "killed after "+seconds(spec.Timeout))}
	case res.ExitCode == 75:
		return tempFail, Report{Blocked, r.hookReason(hook.Drain, h.Name, reasonFile, "exited 75")}
	case res.ExitCode != 0:
		return stop, Report{Failed, r.hookReason(hook.Drain, h.Name, reasonFile, fmt.Sprintf("exited %d", res.ExitCode))}
	}
	return proceed, Report{}
}

// restoreDrain runs a drain's restore; its record goes only once it succeeded,
// so a failed restore is retried after boot.
func (r *Runner) restoreDrain(ctx context.Context, st *state.Store, name string, spec sysd.ExecSpec) {
	// Restoring matters more than the reason file, so it runs regardless.
	if _, err := r.prepareReason(spec.Unit, spec.User, spec.Group); err != nil {
		r.log().Error("preparing restore reason file", "hook", name, "err", err)
	}
	res, err := r.Sys.RunTransient(ctx, spec)
	switch {
	case err != nil:
		r.log().Error("restore failed", "hook", name, "err", err)
		return
	case res.TimedOut:
		r.log().Error("restore failed", "hook", name, "reason", "killed after "+seconds(spec.Timeout))
		return
	case res.ExitCode != 0:
		r.log().Error("restore failed", "hook", name, "exit_code", res.ExitCode)
		return
	}
	if err := st.RemoveDrain(name); err != nil {
		r.log().Error("removing drain record", "hook", name, "err", err)
	}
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

func (r *Runner) currentBootID() (string, error) {
	b, err := fs.ReadFile(r.Paths.FS(), strings.TrimPrefix(r.Paths.BootIDFile(), "/"))
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(b))
	if id == "" {
		return "", errors.New("empty")
	}
	return id, nil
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
