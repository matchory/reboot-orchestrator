package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	iofs "io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/metrics"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/runner"
	"github.com/matchory/reboot-orchestrator/internal/sentinel"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
	"github.com/matchory/reboot-orchestrator/internal/unitfile"
	"github.com/matchory/reboot-orchestrator/internal/window"
)

const statusMetricsFile = "reboot-orchestrator-status.prom"

func stamp(unix int64) string { return time.Unix(unix, 0).UTC().Format(time.RFC3339) }

func cmdStatus(ctx context.Context, env *cliEnv, args []string) int {
	if code := parseNoArgs(env, "status", args); code >= 0 {
		return code
	}
	out := env.Stdout
	st := env.store()
	cfg, cfgErr := config.Load(env.Paths)
	if cfgErr != nil {
		fmt.Fprintf(out, "config: invalid: %v\n", cfgErr)
	}

	timer := "unknown"
	if sys, err := env.systemd(ctx); err != nil {
		timer += " (" + err.Error() + ")"
	} else if on, err := sys.TimerEnabledActive(ctx, "reboot-orchestrator.timer"); err != nil {
		timer += " (" + err.Error() + ")"
	} else if on {
		timer = "enabled"
	} else {
		timer = "disabled"
	}
	fmt.Fprintf(out, "timer: %s\n", timer)

	if reason, since, ok, err := st.Paused(); err != nil {
		fmt.Fprintf(out, "paused: unknown (%v)\n", err)
	} else if ok {
		fmt.Fprintf(out, "paused: yes (%s, since %s)\n", reason, stamp(since))
	} else {
		fmt.Fprintln(out, "paused: no")
	}

	if since, err := st.RequiredSince(); err != nil {
		fmt.Fprintf(out, "reboot required: unknown (%v)\n", err)
	} else if since > 0 {
		fmt.Fprintf(out, "reboot required: yes (since %s)\n", stamp(since))
	} else {
		fmt.Fprintln(out, "reboot required: no")
	}

	fmt.Fprintf(out, "maintenance window: %s\n", windowLine(cfg, cfgErr, env.Clock.Now()))

	if drains, err := st.Drains(); err != nil {
		fmt.Fprintf(out, "pending restores: unknown (%v)\n", err)
	} else if len(drains) == 0 {
		fmt.Fprintln(out, "pending restores: none")
	} else {
		names := make([]string, len(drains))
		for i, d := range drains {
			names[i] = d.Hook
		}
		fmt.Fprintf(out, "pending restores: %s\n", strings.Join(names, ", "))
	}

	fmt.Fprintf(out, "last outcome: %s\n", lastOutcome(env, cfg, cfgErr))

	if since, held, err := st.LockHeld(); err != nil {
		fmt.Fprintf(out, "fleet lock: unknown (%v)\n", err)
	} else if held {
		fmt.Fprintf(out, "fleet lock: held since %s\n", stamp(since))
	} else {
		fmt.Fprintln(out, "fleet lock: not held")
	}
	return 0
}

func parseWindows(cfg config.Config) ([]window.Spec, error) {
	specs := make([]window.Spec, 0, len(cfg.MaintenanceWindows))
	for _, w := range cfg.MaintenanceWindows {
		s, err := window.Parse(w)
		if err != nil {
			return nil, err
		}
		specs = append(specs, s)
	}
	return specs, nil
}

func windowLine(cfg config.Config, cfgErr error, now time.Time) string {
	if cfgErr != nil {
		return "unknown"
	}
	specs, err := parseWindows(cfg)
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	if len(specs) == 0 {
		return "none"
	}
	if occ, ok := window.Current(specs, cfg.TimeZone, now); ok {
		return "open until " + occ.End.UTC().Format(time.RFC3339)
	}
	if occ, ok := window.Next(specs, cfg.TimeZone, now); ok {
		return "next starts " + occ.Start.UTC().Format(time.RFC3339)
	}
	return "none"
}

// lastOutcome reads the last run's record from the state, else (state from
// before it was kept there) from the metrics file `run` wrote.
func lastOutcome(env *cliEnv, cfg config.Config, cfgErr error) string {
	if o, ok, err := env.store().LastOutcome(); err != nil {
		return "unknown (" + err.Error() + ")"
	} else if ok {
		return fmt.Sprintf("%s (%s) at %s", o.Outcome, o.Reason, stamp(o.At))
	}
	if cfgErr != nil || cfg.TextfileDirectory == "" {
		return "unknown (no metrics file)"
	}
	f, err := os.Open(filepath.Join(env.Paths.Abs(cfg.TextfileDirectory), runner.RunMetricsFile))
	if err != nil {
		return "none recorded"
	}
	defer f.Close()
	outcome, reason, ts, ok, err := runner.ParseLastOutcome(f)
	switch {
	case err != nil:
		return "unknown (" + err.Error() + ")"
	case !ok:
		return "none recorded"
	case ts == 0:
		return fmt.Sprintf("%s (%s)", outcome, reason)
	}
	return fmt.Sprintf("%s (%s) at %s", outcome, reason, stamp(ts))
}

func cmdVerify(ctx context.Context, env *cliEnv, args []string) int {
	fs, code := parseFlags(env, "verify", args, func(*flag.FlagSet) {})
	if code >= 0 {
		return code
	}
	var errs []error
	if fs.NArg() == 0 {
		errs = verifyAll(ctx, env)
	} else {
		for _, p := range fs.Args() {
			if err := verifyFile(env, p); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if len(errs) == 0 {
		fmt.Fprintln(env.Stdout, "ok")
		return 0
	}
	for _, err := range errs {
		fmt.Fprintln(env.Stdout, err)
	}
	return 1
}

func verifyAll(ctx context.Context, env *cliEnv) []error {
	var errs []error
	cfg, err := config.Load(env.Paths)
	if err != nil {
		errs = append(errs, err)
		cfg = config.Default()
	} else if _, err := parseWindows(cfg); err != nil {
		errs = append(errs, err)
	}
	sys, err := env.systemd(ctx)
	if err != nil {
		errs = append(errs, err)
		// Without systemd the target members cannot be listed; the files still can.
		_, err = hook.Discover(env.Paths, hookCeilings(cfg))
	} else {
		_, _, err = runner.LoadHooks(ctx, env.Paths, sys, cfg)
	}
	if err != nil {
		errs = append(errs, err)
	}
	return errs
}

func hookCeilings(cfg config.Config) map[hook.Phase]time.Duration {
	return map[hook.Phase]time.Duration{
		hook.Precondition: cfg.Timeouts.Precondition,
		hook.Drain:        cfg.Timeouts.Drain,
		hook.Health:       cfg.Timeouts.Health,
	}
}

// verifyFile lints one file on its own: configs by .conf, hooks by .hook.
func verifyFile(env *cliEnv, file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	switch filepath.Ext(file) {
	case ".conf":
		// config.Load reads the base file at its fixed place, so lend it a
		// scratch root holding only this file.
		root, err := os.MkdirTemp("", "reboot-orchestrator-verify-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(root)
		p := paths.Paths{Root: root}
		target := p.Abs(p.ConfigFile())
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
		cfg, err := config.Load(p)
		if err == nil {
			_, err = parseWindows(cfg)
		}
		if err != nil {
			return errors.New(strings.ReplaceAll(err.Error(), p.ConfigFile(), file))
		}
	case ".hook":
		as, err := unitfile.Parse(bytes.NewReader(data), file)
		if err != nil {
			return err
		}
		f := &unitfile.File{Name: file, Sources: []string{file}, Assignments: as}
		if _, err := hook.Parse(f, hookCeilings(config.Default())); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%s: neither a .conf nor a .hook file", file)
	}
	return nil
}

func cmdCat(ctx context.Context, env *cliEnv, args []string) int {
	fs, code := parseFlags(env, "cat", args, func(*flag.FlagSet) {})
	if code >= 0 {
		return code
	}
	if fs.NArg() != 1 || strings.Contains(fs.Arg(0), "/") {
		fmt.Fprintln(env.Stderr, "usage: reboot-orchestrator cat <hook>")
		return 2
	}
	f, err := unitfile.Load(fs.Arg(0), env.Paths.HookDirs(), env.Paths.FS())
	if err != nil {
		return env.fail("%v", err)
	}
	for i, src := range f.Sources {
		if i > 0 {
			fmt.Fprintln(env.Stdout)
		}
		fmt.Fprintf(env.Stdout, "# %s\n", src)
		if f.Masked {
			fmt.Fprintln(env.Stdout, "# masked")
			continue
		}
		b, err := iofs.ReadFile(env.Paths.FS(), strings.TrimPrefix(path.Clean(src), "/"))
		if err != nil {
			return env.fail("%v", err)
		}
		env.Stdout.Write(b)
		if len(b) > 0 && b[len(b)-1] != '\n' {
			fmt.Fprintln(env.Stdout)
		}
	}
	return 0
}

func cmdMetrics(ctx context.Context, env *cliEnv, args []string) int {
	if code := parseNoArgs(env, "metrics", args); code >= 0 {
		return code
	}
	cfg, err := config.Load(env.Paths)
	if err != nil {
		return env.fail("invalid config: %v", err)
	}
	sys, err := env.systemd(ctx)
	if err != nil {
		return env.fail("%v", err)
	}
	st := env.store()
	enabled, err := sys.TimerEnabledActive(ctx, "reboot-orchestrator.timer")
	if err != nil {
		return env.fail("reading timer state: %v", err)
	}
	_, _, paused, err := st.Paused()
	if err != nil {
		return env.fail("reading pause state: %v", err)
	}
	gauge := func(name, help string, v float64) metrics.Family {
		return metrics.Family{Name: name, Help: help, Samples: []metrics.Sample{{Name: name, Value: v}}}
	}
	b2f := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	fams := []metrics.Family{
		gauge("reboot_orchestrator_enabled", "Timer enabled and active", b2f(enabled)),
		gauge("reboot_orchestrator_paused", "Paused by an operator", b2f(paused)),
	}
	write := func() error {
		dir := ""
		if cfg.TextfileDirectory != "" {
			dir = env.Paths.Abs(cfg.TextfileDirectory)
		}
		return metrics.WriteTextfile(dir, statusMetricsFile, fams)
	}
	res, err := sentinel.Check(ctx, env.Paths, cfg.SentinelPaths, cfg.SentinelCommand, runner.SentinelRun(sys, cfg, sysd.SentinelMetricsUnit))
	if err != nil {
		// The reboot_required gauges are left out rather than guessed, but
		// enabled and paused still say something true.
		if werr := write(); werr != nil {
			fmt.Fprintf(env.Stderr, "reboot-orchestrator: writing metrics: %v\n", werr)
		}
		return env.fail("reboot sentinel: %v", err)
	}
	if err := sentinel.UpdateSince(st, res, env.Clock.Now().Unix()); err != nil {
		return env.fail("recording reboot required: %v", err)
	}
	since, err := st.RequiredSince()
	if err != nil {
		return env.fail("reading reboot required since: %v", err)
	}
	fams = append(fams,
		gauge("reboot_orchestrator_reboot_required", "The reboot sentinel says a reboot is required", b2f(res == sentinel.Required)),
		gauge("reboot_orchestrator_reboot_required_since_timestamp_seconds", "First sighting of the required reboot, 0 when not required", float64(since)),
	)
	if err := write(); err != nil {
		return env.fail("writing metrics: %v", err)
	}
	return 0
}
