package main

import (
	"context"
	"flag"
	"fmt"
	"slices"
	"strings"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/hookexec"
	"github.com/matchory/reboot-orchestrator/internal/host"
	"github.com/matchory/reboot-orchestrator/internal/runner"
	"github.com/matchory/reboot-orchestrator/internal/state"
)

// cmdTestHook runs one hook's action as a run would, without recording
// anything, so a hook can be tried before a real reboot.
func cmdTestHook(ctx context.Context, env *cliEnv, args []string) int {
	var restore, afterBoot bool
	// Flags may follow the hook name.
	var names, flags []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else {
			names = append(names, a)
		}
	}
	_, code := parseFlags(env, "test-hook", flags, func(fs *flag.FlagSet) {
		fs.BoolVar(&restore, "restore", false, "run the drain's ExecRestore=")
		fs.BoolVar(&afterBoot, "after-boot", false, "with --restore: as after a reboot")
	})
	if code >= 0 {
		return code
	}
	if len(names) != 1 || (afterBoot && !restore) {
		fmt.Fprintln(env.Stderr, "usage: rebootctl test-hook <hook> [--restore [--after-boot]]")
		return 2
	}
	name := names[0]

	unlock, err := host.LockRun(env.Paths)
	if err != nil {
		return env.fail("%v", err)
	}
	defer unlock()

	cfg, err := config.Load(env.Paths)
	if err != nil {
		return env.fail("invalid config: %v", err)
	}
	sys, err := env.systemd(ctx)
	if err != nil {
		return env.fail("%v", err)
	}
	byPhase, skipped, err := runner.LoadHooks(ctx, env.Paths, sys, cfg)
	if err != nil {
		return env.fail("invalid hooks: %v", err)
	}
	for _, s := range skipped {
		if s.Name == name {
			fmt.Fprintf(env.Stdout, "skipped: %s (%s)\n", s.Name, s.Condition)
			return 0
		}
	}
	var known []string
	var h *hook.Hook
	for _, hs := range byPhase {
		for i := range hs {
			known = append(known, hs[i].Name)
			if hs[i].Name == name {
				h = &hs[i]
			}
		}
	}
	if h == nil {
		slices.Sort(known)
		return env.fail("no hook %s; hooks: %s", name, strings.Join(known, ", "))
	}
	if h.Phase == hook.Stop {
		return env.fail("%s is a stop hook: it is not run, only stopped with the stop batch", name)
	}
	if restore && h.Phase != hook.Drain {
		return env.fail("%s is a %s hook; only a drain has a restore", name, h.Phase)
	}
	drains, err := env.store().Drains()
	if err != nil {
		return env.fail("reading drain records: %v", err)
	}
	if slices.ContainsFunc(drains, func(r state.DrainRecord) bool { return r.Hook == name }) {
		return env.fail("%s has a pending restore; run `rebootctl restore`", name)
	}

	x := hookexec.Exec{Paths: env.Paths, Sys: sys, Log: env.logger()}
	action := "start"
	if restore {
		action = "restore"
		x.RestoreContext = hookexec.RestoreAborted
		if afterBoot {
			x.RestoreContext = hookexec.RestoreAfterBoot
		}
	}
	a, err := x.Prepare(*h, action)
	if err != nil {
		return env.fail("%s: %v", name, err)
	}
	res, err := a.Run(ctx)
	switch {
	case err != nil:
		return env.fail("%s: %v", name, err)
	case res.OK:
		fmt.Fprintln(env.Stdout, "pass")
		if h.Phase == hook.Drain && !restore {
			fmt.Fprintf(env.Stdout, "drain in effect; undo it with: rebootctl test-hook %s --restore\n", name)
		}
		return 0
	case res.Temporary:
		fmt.Fprintln(env.Stdout, "temporary failure: "+res.Reason)
		hintPartialDrain(env, *h, restore)
		return hookexec.ExitTemporary
	default:
		fmt.Fprintln(env.Stdout, "failure: "+res.Reason)
		hintPartialDrain(env, *h, restore)
		return 1
	}
}

// hintPartialDrain points at the restore a run would have run after a drain
// that did not pass; test-hook leaves it to the operator.
func hintPartialDrain(env *cliEnv, h hook.Hook, restore bool) {
	if h.Phase == hook.Drain && !restore {
		fmt.Fprintf(env.Stdout, "the drain may have done part of its work; undo it with: rebootctl test-hook %s --restore\n", h.Name)
	}
}
