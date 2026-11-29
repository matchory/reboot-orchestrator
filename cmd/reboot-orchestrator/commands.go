package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/fleetlock"
	"github.com/matchory/reboot-orchestrator/internal/hookexec"
	"github.com/matchory/reboot-orchestrator/internal/host"
	"github.com/matchory/reboot-orchestrator/internal/postboot"
	"github.com/matchory/reboot-orchestrator/internal/runner"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

func (e *cliEnv) store() *state.Store {
	return &state.Store{Dir: e.Paths.Abs(e.Paths.StateDir())}
}

func (e *cliEnv) fail(format string, a ...any) int {
	fmt.Fprintf(e.Stderr, "reboot-orchestrator: "+format+"\n", a...)
	return 1
}

func (e *cliEnv) systemd(ctx context.Context) (sysd.Systemd, error) {
	sys, err := e.NewSystemd(ctx)
	if err != nil {
		return nil, fmt.Errorf("connecting to systemd: %w", err)
	}
	return sys, nil
}

// fleetLocker is nil when no URL is configured.
func (e *cliEnv) fleetLocker(cfg config.Config) (runner.FleetLocker, error) {
	if cfg.FleetLock.URL == "" {
		return nil, nil
	}
	id, err := fleetlock.ReadMachineID(e.Paths.FS())
	if err != nil {
		return nil, fmt.Errorf("FleetLock is configured but the machine-id is unusable: %w", err)
	}
	return &fleetlock.Client{URL: cfg.FleetLock.URL, Group: cfg.FleetLock.Group, ID: fleetlock.NodeID(id)}, nil
}

// fleetLockerForRun tolerates an invalid config: the runner reports it itself.
func (e *cliEnv) fleetLockerForRun() (runner.FleetLocker, error) {
	cfg, err := config.Load(e.Paths)
	if err != nil {
		return nil, nil
	}
	return e.fleetLocker(cfg)
}

func cmdRun(ctx context.Context, env *cliEnv, args []string) int {
	var o runner.Options
	fs, code := parseFlags(env, "run", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&o.DryRun, "dry-run", false, "run every gate, print what would happen, change nothing")
		fs.BoolVar(&o.IgnoreWindow, "ignore-maintenance-window", false, "reboot outside the maintenance window")
	})
	if code >= 0 {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprint(env.Stderr, usage)
		return 2
	}
	sys, err := env.systemd(ctx)
	if err != nil {
		return env.fail("%v", err)
	}
	fl, err := env.fleetLockerForRun()
	if err != nil {
		return env.fail("%v", err)
	}
	o.Out = env.Stdout
	r := &runner.Runner{Paths: env.Paths, Sys: sys, Clock: env.Clock, Log: env.logger(), FleetLock: fl}
	rep := r.Run(ctx, o)
	if !o.DryRun {
		env.summary(rep)
	}
	if rep.Outcome == runner.Failed {
		return 1
	}
	return 0
}

func (e *cliEnv) postBoot(ctx context.Context, withFleet bool) (*postboot.PostBoot, error) {
	sys, err := e.systemd(ctx)
	if err != nil {
		return nil, err
	}
	pb := &postboot.PostBoot{Paths: e.Paths, Sys: sys, Clock: e.Clock, Log: e.logger()}
	if withFleet {
		if pb.FleetLock, err = e.fleetLockerForRun(); err != nil {
			return nil, err
		}
	}
	return pb, nil
}

func cmdRestore(ctx context.Context, env *cliEnv, args []string) int {
	if code := parseNoArgs(env, "restore", args); code >= 0 {
		return code
	}
	pb, err := env.postBoot(ctx, false)
	if err != nil {
		return env.fail("%v", err)
	}
	if err := pb.Restore(ctx); err != nil {
		return env.fail("restore: %v", err)
	}
	return 0
}

func cmdHealthCheck(ctx context.Context, env *cliEnv, args []string) int {
	if code := parseNoArgs(env, "health-check", args); code >= 0 {
		return code
	}
	pb, err := env.postBoot(ctx, true)
	if err != nil {
		return env.fail("%v", err)
	}
	if err := pb.HealthCheck(ctx); err != nil {
		return env.fail("health check: %v", err)
	}
	return 0
}

func cmdPause(ctx context.Context, env *cliEnv, args []string) int {
	var reason string
	fs, code := parseFlags(env, "pause", args, func(fs *flag.FlagSet) {
		fs.StringVar(&reason, "reason", "", "why reboots are held (required)")
	})
	if code >= 0 {
		return code
	}
	if strings.TrimSpace(reason) == "" || fs.NArg() > 0 {
		fmt.Fprintln(env.Stderr, "usage: reboot-orchestrator pause --reason <text>")
		return 2
	}
	if err := env.store().Pause(reason, env.Clock.Now().Unix()); err != nil {
		return env.fail("pause: %v", err)
	}
	return 0
}

func cmdUnpause(ctx context.Context, env *cliEnv, args []string) int {
	if code := parseNoArgs(env, "unpause", args); code >= 0 {
		return code
	}
	if err := env.store().Unpause(); err != nil {
		return env.fail("unpause: %v", err)
	}
	return 0
}

// lockIdle takes the run lock for a command that changes what a run relies
// on; the caller releases it. Exit code -1 means it is held.
func (e *cliEnv) lockIdle() (unlock func(), code int) {
	unlock, err := host.LockRun(e.Paths)
	if errors.Is(err, host.ErrLocked) {
		return nil, e.fail("run in progress")
	}
	if err != nil {
		return nil, e.fail("run lock: %v", err)
	}
	return unlock, -1
}

func cmdReleaseLock(ctx context.Context, env *cliEnv, args []string) int {
	var forget bool
	fs, code := parseFlags(env, "release-lock", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&forget, "forget", false, "clear the local lock record without contacting the FleetLock server")
	})
	if code >= 0 {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(env.Stderr, "usage: reboot-orchestrator release-lock [--forget]")
		return 2
	}
	unlock, code := env.lockIdle()
	if code >= 0 {
		return code
	}
	defer unlock()
	st := env.store()
	if forget {
		if err := st.ClearLockHeld(); err != nil {
			return env.fail("clearing the lock record: %v", err)
		}
		fmt.Fprintln(env.Stderr, "reboot-orchestrator: lock record cleared; a server-side lock, if any, stays held")
		return 0
	}
	cfg, err := config.Load(env.Paths)
	if err != nil {
		return env.fail("invalid config: %v (release-lock --forget clears the local record only)", err)
	}
	fl, err := env.fleetLocker(cfg)
	if err != nil {
		return env.fail("%v", err)
	}
	if fl == nil {
		if _, held, err := st.LockHeld(); err == nil && held {
			return env.fail("no FleetLock URL configured; the lock record remains in %s (release-lock --forget clears it)", env.Paths.StateDir())
		}
		return env.fail("no FleetLock URL configured (release-lock --forget clears the local record only)")
	}
	if err := fl.SteadyState(ctx); err != nil {
		return env.fail("releasing the fleet lock: %v", err)
	}
	if err := st.ClearLockHeld(); err != nil {
		return env.fail("clearing the lock record: %v", err)
	}
	return 0
}

func cmdForgetDrain(ctx context.Context, env *cliEnv, args []string) int {
	var all bool
	fs, code := parseFlags(env, "forget-drain", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&all, "all", false, "forget every drain record")
	})
	if code >= 0 {
		return code
	}
	if fs.NArg() > 1 || all == (fs.NArg() == 1) {
		fmt.Fprintln(env.Stderr, "usage: reboot-orchestrator forget-drain <hook> | --all")
		return 2
	}
	unlock, code := env.lockIdle()
	if code >= 0 {
		return code
	}
	defer unlock()
	st := env.store()
	recs, err := st.Drains()
	if err != nil {
		return env.fail("reading drain records: %v", err)
	}
	var forget []string
	for _, r := range recs {
		if all || r.Hook == fs.Arg(0) {
			forget = append(forget, r.Hook)
		}
	}
	if !all && len(forget) == 0 {
		return env.fail("no drain record for %s", fs.Arg(0))
	}
	for _, name := range forget {
		if err := st.RemoveDrain(name); err != nil {
			return env.fail("removing the drain record of %s: %v", name, err)
		}
		fmt.Fprintf(env.Stderr, "reboot-orchestrator: forgot the drain record of %s without running its restore; what it drained stays drained\n", name)
	}
	return 0
}

// exitDeferred is EX_TEMPFAIL, which precondition hooks use for "try again".
const exitDeferred = 75

func cmdDeferWhileActive(ctx context.Context, env *cliEnv, args []string) int {
	fs, code := parseFlags(env, "defer-while-active", args, func(*flag.FlagSet) {})
	if code >= 0 {
		return code
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(env.Stderr, "usage: reboot-orchestrator defer-while-active <glob>...")
		return 2
	}
	sys, err := env.systemd(ctx)
	if err != nil {
		return env.fail("%v", err)
	}
	active, err := sys.ActiveUnits(ctx, fs.Args())
	if err != nil {
		return env.fail("listing active units: %v", err)
	}
	if len(active) == 0 {
		return 0
	}
	msg := fmt.Sprintf("deferred: %s active", active[0])
	fmt.Fprintln(env.Stderr, msg)
	if f := env.Getenv("REBOOT_ORCHESTRATOR_REASON_FILE"); f != "" {
		if err := hookexec.WriteReason(env.Paths.Abs(f), msg); err != nil {
			fmt.Fprintf(env.Stderr, "reboot-orchestrator: writing the reason file: %v\n", err)
		}
	}
	return exitDeferred
}
