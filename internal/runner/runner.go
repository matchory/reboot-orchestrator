// Package runner implements `run`: the gates before a reboot and the reboot.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/clock"
	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/host"
	"github.com/matchory/reboot-orchestrator/internal/logging"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/sentinel"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

type FleetLocker interface {
	PreReboot(ctx context.Context) error
	SteadyState(ctx context.Context) error
}

type Options struct {
	DryRun, IgnoreWindow bool
	Out                  io.Writer // dry-run report
}

type Runner struct {
	Paths     paths.Paths
	Sys       sysd.Systemd
	Clock     clock.Clock
	Log       *slog.Logger
	FleetLock FleetLocker // nil if unconfigured
}

// run is the state of one Run across its attempts.
type run struct {
	o     Options
	st    *state.Store
	start time.Time

	cfg   config.Config // last valid config
	cfgOK bool

	sentinelNotRequired bool

	// windowEnd is the end of the window the run's start falls in, zero
	// outside one; the first attempt that gets that far binds it.
	windowBound bool
	windowEnd   time.Time
}

// Run never panics; the caller maps Failed to exit 1, everything else to 0.
func (r *Runner) Run(ctx context.Context, o Options) (rep Report) {
	// A copy with a logger set, so methods log through r.Log.
	rc := *r
	rc.Log = logging.OrDiscard(r.Log)
	r = &rc
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.DryRun {
		defer func() {
			if rep.Outcome == Rebooting {
				fmt.Fprintln(o.Out, "would reboot")
			} else {
				fmt.Fprintf(o.Out, "would not reboot: %s: %s\n", rep.Outcome, rep.Reason)
			}
		}()
	}
	// Runs first, so the report above covers a panic too.
	defer func() {
		if v := recover(); v != nil {
			rep = Report{Failed, fmt.Sprintf("internal error: %v", v)}
		}
	}()
	unlock, err := host.LockRun(r.Paths)
	if errors.Is(err, host.ErrLocked) {
		return Report{Blocked, "another run in progress"}
	}
	if err != nil {
		return Report{Failed, err.Error()}
	}
	defer unlock()

	rn := &run{o: o, st: state.Open(r.Paths), start: r.Clock.Now()}
	rep = r.loop(ctx, rn)
	if o.DryRun {
		return rep
	}
	if err := updateCounter(rn.st, rep, rn.sentinelNotRequired); err != nil {
		r.Log.Error("updating unsuccessful runs counter", "err", err)
	}
	// Without a valid config the TextfileDirectory is unknown; the failed unit is the signal.
	if rn.cfgOK {
		r.writeMetrics(rn.cfg, rn.st, rep)
	} else {
		r.recordOutcome(rn.st, rep)
	}
	return rep
}

// loop retries temporary failures until the cutoff of the window the run is
// bound to.
func (r *Runner) loop(ctx context.Context, rn *run) Report {
	for {
		res, rep := r.attempt(ctx, rn)
		if res != tempFail {
			return rep
		}
		if rn.o.DryRun || rn.o.IgnoreWindow {
			return Report{Blocked, "temporary failure: " + rep.Reason}
		}
		if rn.windowEnd.IsZero() {
			return Report{Blocked, "outside the maintenance window"}
		}
		interval := rn.cfg.RetryInterval
		next := r.Clock.Now().Add(interval)
		if next.After(rn.windowEnd.Add(-rn.cfg.CutoffDuration())) {
			return Report{WindowClosed, rep.Reason}
		}
		r.Log.Info("temporary failure, retrying", "reason", rep.Reason, "retry_in", interval)
		if err := r.Clock.Sleep(ctx, interval); err != nil {
			return Report{Failed, "interrupted: " + err.Error()}
		}
	}
}

// attempt runs the gates (pause, config, sentinel, pending restores, hooks,
// inhibitors, preconditions, window), then hands over to commit.
func (r *Runner) attempt(ctx context.Context, rn *run) (stepResult, Report) {
	cfg, cfgErr := config.Load(r.Paths)
	if cfgErr == nil {
		rn.cfg, rn.cfgOK = cfg, true
	}

	reason, _, paused, err := rn.st.Paused()
	if err != nil {
		return stop, Report{Failed, "reading pause state: " + err.Error()}
	}
	if paused {
		return stop, Report{Paused, reason}
	}

	if cfgErr != nil {
		return stop, Report{Failed, "invalid config: " + cfgErr.Error()}
	}
	if !rn.windowBound {
		rn.bindWindow(cfg)
	}

	required, err := sentinel.Check(ctx, r.Paths, cfg.SentinelPaths, cfg.SentinelCommand, SentinelRun(r.Sys, cfg, sysd.SentinelUnit))
	if err != nil {
		return stop, Report{Failed, "reboot sentinel: " + err.Error()}
	}
	rn.sentinelNotRequired = !required
	if !rn.o.DryRun {
		if err := sentinel.UpdateSince(rn.st, required, r.Clock.Now().Unix()); err != nil {
			return stop, Report{Failed, "recording reboot required: " + err.Error()}
		}
	}
	if rn.sentinelNotRequired {
		return stop, Report{NotRequired, "no reboot required"}
	}

	if res, rep := pendingGate(rn.st); res != proceed {
		return res, rep
	}

	hooks, skipped, err := LoadHooks(ctx, r.Paths, r.Sys, cfg)
	if err != nil {
		return stop, Report{Blocked, "invalid hooks: " + err.Error()}
	}
	if rn.o.DryRun {
		printHooks(rn.o.Out, hooks, skipped)
	}
	if err := requireHooks(cfg, hooks); err != nil {
		return stop, Report{Blocked, err.Error()}
	}

	if res, rep := r.inhibitorGate(ctx); res != proceed {
		return res, rep
	}

	for _, h := range hooks[hook.Precondition] {
		if res, rep := r.runPrecondition(ctx, h, rn.o.DryRun); res != proceed {
			return res, rep
		}
	}

	if !rn.o.IgnoreWindow {
		if res, rep := rn.windowGate(r.Clock.Now(), cfg.CutoffDuration()); res != proceed {
			return res, rep
		}
	}
	if rn.o.DryRun {
		return stop, Report{Rebooting, "would reboot"}
	}
	return r.commit(ctx, rn, cfg, hooks[hook.Drain], hooks[hook.Stop])
}

func printHooks(w io.Writer, hooks map[hook.Phase][]hook.Hook, skipped []hook.Skip) {
	for _, ph := range hook.Phases {
		fmt.Fprintf(w, "%s:\n", ph)
		for _, h := range hooks[ph] {
			line := "  " + h.Name
			if h.FromTarget {
				line += " (target)"
			}
			if h.Description != "" {
				line += " — " + h.Description
			}
			fmt.Fprintln(w, line)
		}
		for _, s := range skipped {
			if s.Phase == ph {
				fmt.Fprintf(w, "  skipped: %s (%s)\n", s.Name, s.Condition)
			}
		}
	}
}
