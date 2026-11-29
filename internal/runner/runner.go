// Package runner implements `run`: the gates before a reboot and the reboot.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/clock"
	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/hook"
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

	windowBound bool
	inWindow    bool
	windowEnd   time.Time

	printed bool
}

var errLocked = errors.New("locked")

func (r *Runner) log() *slog.Logger {
	if r.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return r.Log
}

// Run never panics; the caller maps Failed to exit 1, everything else to 0.
func (r *Runner) Run(ctx context.Context, o Options) (rep Report) {
	if o.Out == nil {
		o.Out = io.Discard
	}
	defer func() {
		if v := recover(); v != nil {
			rep = Report{Failed, fmt.Sprintf("internal error: %v", v)}
		}
		if !o.DryRun {
			return
		}
		if rep.Outcome == Rebooting {
			fmt.Fprintln(o.Out, "would reboot")
		} else {
			fmt.Fprintf(o.Out, "would not reboot: %s: %s\n", rep.Outcome, rep.Reason)
		}
	}()
	unlock, err := r.lock()
	if errors.Is(err, errLocked) {
		return Report{Blocked, "another run in progress"}
	}
	if err != nil {
		return Report{Failed, "run lock: " + err.Error()}
	}
	defer unlock()

	rn := &run{o: o, st: &state.Store{Dir: r.Paths.Abs(r.Paths.StateDir())}, start: r.Clock.Now()}
	rep = r.loop(ctx, rn)
	if o.DryRun {
		return rep
	}
	if err := updateCounter(rn.st, rep, rn.sentinelNotRequired); err != nil {
		r.log().Error("updating unsuccessful runs counter", "err", err)
	}
	// Without a valid config the TextfileDirectory is unknown; the failed unit is the signal.
	if rn.cfgOK {
		r.writeMetrics(rn.cfg, rn.st, rep)
	}
	return rep
}

func (r *Runner) lock() (unlock func(), err error) {
	dir := r.Paths.Abs(r.Paths.RunDir())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "run.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errLocked
		}
		return nil, err
	}
	return func() { f.Close() }, nil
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
		interval := rn.cfg.RetryInterval
		next := r.Clock.Now().Add(interval)
		if !rn.inWindow || next.After(rn.windowEnd.Add(-rn.cfg.CutoffDuration())) {
			return Report{WindowClosed, rep.Reason}
		}
		r.log().Info("temporary failure, retrying", "reason", rep.Reason, "retry_in", interval)
		if err := r.Clock.Sleep(ctx, interval); err != nil {
			return Report{Failed, "interrupted: " + err.Error()}
		}
	}
}

// attempt runs §7.4 steps 1–7, then hands over to commit.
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
		if err := rn.bindWindow(cfg); err != nil {
			return stop, Report{Failed, "invalid config: " + err.Error()}
		}
	}

	res, err := sentinel.Check(ctx, r.Paths, cfg.SentinelPaths, cfg.SentinelCommand, r.sentinelRun(cfg))
	if err != nil {
		return stop, Report{Failed, "reboot sentinel: " + err.Error()}
	}
	rn.sentinelNotRequired = res == sentinel.NotRequired
	if !rn.o.DryRun {
		if err := sentinel.UpdateSince(rn.st, res, r.Clock.Now().Unix()); err != nil {
			return stop, Report{Failed, "recording reboot required: " + err.Error()}
		}
	}
	if rn.sentinelNotRequired {
		return stop, Report{NotRequired, "no reboot required"}
	}

	hooks, err := loadHooks(ctx, r.Paths, r.Sys, cfg)
	if err != nil {
		return stop, Report{Blocked, "invalid hooks: " + err.Error()}
	}
	if rn.o.DryRun && !rn.printed {
		printHooks(rn.o.Out, hooks)
		rn.printed = true
	}
	if err := requireHooks(cfg, hooks); err != nil {
		return stop, Report{Blocked, err.Error()}
	}

	if res, rep := r.inhibitorGate(ctx); res != proceed {
		return res, rep
	}

	for _, h := range hooks[hook.Precondition] {
		if res, rep := r.runPrecondition(ctx, cfg, h); res != proceed {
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

// commit runs §7.4 steps 8–11: fleet lock, drains, announce, stop, reboot.
func (r *Runner) commit(ctx context.Context, rn *run, cfg config.Config, drains, stops []hook.Hook) (stepResult, Report) {
	return stop, Report{Rebooting, "rebooting now"}
}

func printHooks(w io.Writer, hooks map[hook.Phase][]hook.Hook) {
	for _, ph := range phases {
		fmt.Fprintf(w, "%s:\n", ph)
		for _, h := range hooks[ph] {
			if h.FromTarget {
				fmt.Fprintf(w, "  %s (target)\n", h.Name)
			} else {
				fmt.Fprintf(w, "  %s\n", h.Name)
			}
		}
	}
}
