package runner

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/duration"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
	"github.com/matchory/reboot-orchestrator/internal/window"
)

// LoadHooks discovers the .hook files and target members of every phase,
// fills in each hook's timeout and orders each phase; skipped are the hooks
// whose conditions are false. Any invalid hook or unresolvable order is an
// error.
func LoadHooks(ctx context.Context, p paths.Paths, sys sysd.Systemd, cfg config.Config) (byPhase map[hook.Phase][]hook.Hook, skipped []hook.Skip, err error) {
	ceilings := cfg.Timeouts.Ceilings()
	d, err := hook.Discover(p, ceilings)
	if err != nil {
		return nil, nil, err
	}
	all := d.Hooks
	for _, ph := range []hook.Phase{hook.Precondition, hook.Stop, hook.Health} {
		th, err := TargetHooks(ctx, sys, ph)
		if err != nil {
			return nil, nil, err
		}
		all = append(all, th...)
	}
	known := map[string]bool{}
	for _, h := range all {
		known[h.Name] = true
	}
	byPhase = map[hook.Phase][]hook.Hook{}
	for _, h := range all {
		if h.Timeout == 0 {
			h.Timeout = ceilings[h.Phase]
		}
		byPhase[h.Phase] = append(byPhase[h.Phase], h)
	}
	for _, ph := range hook.Phases {
		ordered, err := hook.Order(byPhase[ph], known)
		if err != nil {
			return nil, nil, err
		}
		byPhase[ph] = ordered
	}
	return byPhase, d.Skipped, nil
}

func requireHooks(cfg config.Config, hooks map[hook.Phase][]hook.Hook) error {
	for _, ph := range cfg.RequireHooks {
		if len(hooks[ph]) == 0 {
			return fmt.Errorf("RequireHooks=%s but there is no %s hook", ph, ph)
		}
	}
	return nil
}

// SentinelRun returns the function that runs the sentinel command as a
// transient unit named unit, for sentinel.Check.
func SentinelRun(sys sysd.Systemd, cfg config.Config, unit string) func(context.Context, []string) (int, error) {
	return func(ctx context.Context, argv []string) (int, error) {
		res, err := sys.RunTransient(ctx, sysd.ExecSpec{Unit: unit, Argv: argv, Timeout: cfg.Timeouts.Precondition})
		if err != nil {
			return 0, err
		}
		if res.TimedOut {
			return 0, fmt.Errorf("killed after %s", duration.Seconds(cfg.Timeouts.Precondition))
		}
		return res.ExitCode, nil
	}
}

// pendingGate blocks while the previous reboot is unfinished, so a run never
// takes over or releases what that reboot still holds.
func pendingGate(st *state.Store) (stepResult, Report) {
	pending, err := st.PendingRestores()
	if err != nil {
		return stop, Report{Failed, "reading drain records: " + err.Error()}
	}
	if len(pending) > 0 {
		return stop, Report{Blocked, "restore pending: " + strings.Join(pending, ", ")}
	}
	_, held, err := st.LockHeld()
	if err != nil {
		return stop, Report{Failed, "reading fleet lock record: " + err.Error()}
	}
	if held {
		return stop, Report{Blocked, "fleet lock still held from the previous reboot (health check not passed; release-lock to override)"}
	}
	return proceed, Report{}
}

func (r *Runner) inhibitorGate(ctx context.Context) (stepResult, Report) {
	i, err := r.shutdownBlocker(ctx)
	if err != nil {
		return stop, Report{Failed, err.Error()}
	}
	if i != nil {
		return tempFail, Report{Blocked, fmt.Sprintf("shutdown inhibited by %s: %s", i.Who, i.Why)}
	}
	return proceed, Report{}
}

// shutdownBlocker returns the first inhibitor holding back a shutdown, or nil.
func (r *Runner) shutdownBlocker(ctx context.Context) (*sysd.Inhibitor, error) {
	list, err := r.Sys.Inhibitors(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing shutdown inhibitors: %w", err)
	}
	for _, i := range list {
		if sysd.BlocksShutdown(i) {
			return &i, nil
		}
	}
	return nil, nil
}

// bindWindow fixes the run to the window its start falls in.
func (rn *run) bindWindow(cfg config.Config) {
	occ, _ := window.Current(cfg.Windows, cfg.TimeZone, rn.start)
	rn.windowBound, rn.windowEnd = true, occ.End
}

func (rn *run) windowGate(now time.Time, cutoff time.Duration) (stepResult, Report) {
	if rn.windowEnd.IsZero() {
		return stop, Report{Blocked, "outside the maintenance window"}
	}
	if left := rn.windowEnd.Sub(now); left < cutoff {
		return stop, Report{Blocked, fmt.Sprintf("%s left in the maintenance window, less than the cutoff %s", max(left, 0).Round(time.Second), cutoff)}
	}
	return proceed, Report{}
}
