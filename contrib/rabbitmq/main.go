// Command rabbitmq is a precondition and a drain hook for a RabbitMQ node
// installed on the host.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

func main() {
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), `Usage: rabbitmq check|drain|restore

check exits 75 while this node is quorum critical (its quorum queues would
lose their majority without it), 1 when the node does not answer. drain puts
the node into maintenance mode; restore waits for it and takes it out again,
unless it was in maintenance before the drain.

Environment:
  RABBITMQ_START_TIMEOUT  how long restore waits for the node, a systemd time span (default 5m)
`)
	}
	flag.Parse()
	os.Exit(run(context.Background(), flag.Args(), os.Getenv, runCLI, os.Stderr))
}

func runCLI(ctx context.Context, name string, args ...string) (string, int, error) {
	return runCommand(ctx, "/usr/sbin/"+name, args...)
}

// runCommand returns stdout alone on success, so a warning on stderr cannot
// corrupt JSON output; on failure stderr follows, for the reason.
func runCommand(ctx context.Context, path string, args ...string) (string, int, error) {
	out, err := exec.CommandContext(ctx, path, args...).Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return string(out) + string(ee.Stderr), ee.ExitCode(), nil
	}
	return string(out), 0, err
}

func run(ctx context.Context, args []string, getenv func(string) string, cli cliRunner, stderr io.Writer) int {
	finish := func(code int, reason string) int { return hookexit.Finish(code, reason, getenv, stderr) }
	if len(args) != 1 {
		return finish(hookexit.Fail, "usage: rabbitmq check, drain or restore")
	}
	switch args[0] {
	case "check":
		return finish(check(ctx, cli))
	case "drain", "restore":
	default:
		return finish(hookexit.Fail, "usage: rabbitmq check, drain or restore")
	}
	stateDir := getenv("STATE_DIRECTORY")
	if stateDir == "" {
		return finish(hookexit.Fail, "STATE_DIRECTORY is not set")
	}
	if args[0] == "drain" {
		return finish(drain(ctx, cli, stateDir))
	}
	timeout, err := hookexit.EnvDuration(getenv, "RABBITMQ_START_TIMEOUT", 5*time.Minute)
	if err != nil {
		return finish(hookexit.Fail, "RABBITMQ_START_TIMEOUT: "+err.Error())
	}
	return finish(restore(ctx, cli, stateDir, timeout))
}
