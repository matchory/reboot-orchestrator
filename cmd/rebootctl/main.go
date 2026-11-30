// Command rebootctl reboots systemd hosts safely; it is also the
// systemd generator of the maintenance-window timer.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/coreos/go-systemd/v22/journal"

	"github.com/matchory/reboot-orchestrator/internal/clock"
	"github.com/matchory/reboot-orchestrator/internal/generator"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/runner"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
	sysdbus "github.com/matchory/reboot-orchestrator/internal/sysd/dbus"
)

// cliEnv is everything a command touches outside its arguments, so tests can
// swap it.
type cliEnv struct {
	Paths      paths.Paths
	Clock      clock.Clock
	NewSystemd func(ctx context.Context) (sysd.Systemd, error)
	Getenv     func(string) string
	Stdout     io.Writer
	Stderr     io.Writer
	// JournalSend writes a record through the journal's native protocol; nil
	// when there is no journal to talk to.
	JournalSend func(msg string, fields map[string]string, failed bool) error
}

const usage = `usage: rebootctl <command> [args]

commands:
  run [--dry-run] [--ignore-maintenance-window]
  restore
  health-check
  status
  pause --reason <text>
  unpause
  release-lock [--forget]
  forget-drain <hook> | --all
  verify [path...]
  cat <hook>
  metrics
  defer-while-active <glob>...
  test-hook <hook> [--restore [--after-boot]]
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	env := &cliEnv{
		Paths:  paths.Paths{},
		Clock:  clock.Real{},
		Getenv: os.Getenv,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}
	env.NewSystemd = func(ctx context.Context) (sysd.Systemd, error) { return sysdbus.New(ctx, env.logger()) }
	if journal.Enabled() {
		env.JournalSend = func(msg string, fields map[string]string, failed bool) error {
			pri := journal.PriInfo
			if failed {
				pri = journal.PriErr
			}
			return journal.Send(msg, pri, fields)
		}
	}
	code := dispatch(ctx, env, os.Args)
	stop()
	os.Exit(code)
}

func dispatch(ctx context.Context, env *cliEnv, argv []string) int {
	if filepath.Base(argv[0]) == "reboot-orchestrator-generator" {
		if len(argv) < 2 {
			fmt.Fprintln(env.Stderr, "usage: reboot-orchestrator-generator <normal-dir> [early-dir late-dir]")
			return 2
		}
		if err := generator.Generate(env.Paths, argv[1]); err != nil {
			fmt.Fprintln(env.Stderr, "reboot-orchestrator-generator:", err)
			return 1
		}
		return 0
	}
	if len(argv) < 2 {
		fmt.Fprint(env.Stderr, usage)
		return 2
	}
	cmds := map[string]func(context.Context, *cliEnv, []string) int{
		"run":                cmdRun,
		"restore":            cmdRestore,
		"health-check":       cmdHealthCheck,
		"status":             cmdStatus,
		"pause":              cmdPause,
		"unpause":            cmdUnpause,
		"release-lock":       cmdReleaseLock,
		"forget-drain":       cmdForgetDrain,
		"verify":             cmdVerify,
		"cat":                cmdCat,
		"metrics":            cmdMetrics,
		"defer-while-active": cmdDeferWhileActive,
		"test-hook":          cmdTestHook,
	}
	cmd, ok := cmds[argv[1]]
	if !ok {
		fmt.Fprintf(env.Stderr, "rebootctl: unknown command %q\n%s", argv[1], usage)
		return 2
	}
	return cmd(ctx, env, argv[2:])
}

// parseFlags returns the exit code to stop with, or -1 to carry on.
func parseFlags(env *cliEnv, name string, args []string, define func(*flag.FlagSet)) (*flag.FlagSet, int) {
	fs := flag.NewFlagSet("rebootctl "+name, flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	define(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return fs, 0
		}
		return fs, 2
	}
	return fs, -1
}

func (e *cliEnv) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(e.Stderr, nil))
}

// summary logs the run's outcome as one record. Under journald it goes through
// the native protocol so the fields are indexed.
func (e *cliEnv) summary(rep runner.Report) {
	msg := fmt.Sprintf("run finished: %s: %s", rep.Outcome, rep.Reason)
	if e.Getenv("JOURNAL_STREAM") != "" && e.JournalSend != nil {
		err := e.JournalSend(msg, map[string]string{
			"REBOOT_ORCHESTRATOR_OUTCOME": string(rep.Outcome),
			"REBOOT_ORCHESTRATOR_REASON":  strings.ReplaceAll(rep.Reason, "\x00", ""),
		}, rep.Outcome == runner.Failed)
		if err == nil {
			return
		}
	}
	e.logger().Info(msg, "REBOOT_ORCHESTRATOR_OUTCOME", string(rep.Outcome), "REBOOT_ORCHESTRATOR_REASON", rep.Reason)
}

// parseNoArgs is parseFlags for commands that take no flags or arguments.
func parseNoArgs(env *cliEnv, name string, args []string) int {
	fs, code := parseFlags(env, name, args, func(*flag.FlagSet) {})
	if code >= 0 {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(env.Stderr, "rebootctl %s: unexpected argument %q\n", name, fs.Arg(0))
		return 2
	}
	return -1
}
