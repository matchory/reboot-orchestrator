package runner

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/hookexec"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
	"github.com/matchory/reboot-orchestrator/internal/window"
)

var phases = []hook.Phase{hook.Precondition, hook.Drain, hook.Stop, hook.Health}

// LoadHooks discovers the .hook files and target members of every phase and
// orders each phase; skipped are the hooks whose conditions are false. Any
// invalid hook or unresolvable order is an error.
func LoadHooks(ctx context.Context, p paths.Paths, sys sysd.Systemd, cfg config.Config) (byPhase map[hook.Phase][]hook.Hook, skipped []hook.Skip, err error) {
	d, err := hook.Discover(p, map[hook.Phase]time.Duration{
		hook.Precondition: cfg.Timeouts.Precondition,
		hook.Drain:        cfg.Timeouts.Drain,
		hook.Health:       cfg.Timeouts.Health,
	})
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
		if h.FromTarget {
			// A unit's own After=/Before= name systemd's units too; only
			// edges between hooks and members order a phase.
			h.After, h.Before = onlyKnown(h.After, known), onlyKnown(h.Before, known)
		}
		byPhase[h.Phase] = append(byPhase[h.Phase], h)
	}
	for _, ph := range phases {
		ordered, err := hook.Order(byPhase[ph], known)
		if err != nil {
			return nil, nil, err
		}
		byPhase[ph] = ordered
	}
	return byPhase, d.Skipped, nil
}

func onlyKnown(names []string, known map[string]bool) []string {
	var out []string
	for _, n := range names {
		if known[n] {
			out = append(out, n)
		}
	}
	return out
}

func requireHooks(cfg config.Config, hooks map[hook.Phase][]hook.Hook) error {
	for _, ph := range cfg.RequireHooks {
		if len(hooks[hook.Phase(ph)]) == 0 {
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
			return 0, fmt.Errorf("killed after %s", hookexec.Seconds(cfg.Timeouts.Precondition))
		}
		return res.ExitCode, nil
	}
}

// pendingGate blocks while the previous reboot is unfinished, so a run never
// takes over or releases what that reboot still holds.
func pendingGate(st *state.Store) (stepResult, Report) {
	drains, err := st.Drains()
	if err != nil {
		return stop, Report{Failed, "reading drain records: " + err.Error()}
	}
	if len(drains) > 0 {
		names := make([]string, len(drains))
		for i, d := range drains {
			names[i] = d.Hook
		}
		return stop, Report{Blocked, "restore pending: " + strings.Join(names, ", ")}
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
	list, err := r.Sys.Inhibitors(ctx)
	if err != nil {
		return stop, Report{Failed, "listing shutdown inhibitors: " + err.Error()}
	}
	for _, i := range list {
		if sysd.BlocksShutdown(i) {
			return tempFail, Report{Blocked, fmt.Sprintf("shutdown inhibited by %s: %s", i.Who, i.Why)}
		}
	}
	return proceed, Report{}
}

// bindWindow fixes the run to the window its start falls in.
func (rn *run) bindWindow(cfg config.Config) error {
	specs := make([]window.Spec, 0, len(cfg.MaintenanceWindows))
	for _, w := range cfg.MaintenanceWindows {
		s, err := window.Parse(w)
		if err != nil {
			return err
		}
		specs = append(specs, s)
	}
	occ, ok := window.Current(specs, cfg.TimeZone, rn.start)
	rn.windowBound, rn.inWindow, rn.windowEnd = true, ok, occ.End
	return nil
}

func (rn *run) windowGate(now time.Time, cutoff time.Duration) (stepResult, Report) {
	if !rn.inWindow {
		return stop, Report{Blocked, "outside the maintenance window"}
	}
	if left := rn.windowEnd.Sub(now); left < cutoff {
		return stop, Report{Blocked, fmt.Sprintf("%s left in the maintenance window, less than the cutoff %s", max(left, 0).Round(time.Second), cutoff)}
	}
	return proceed, Report{}
}
