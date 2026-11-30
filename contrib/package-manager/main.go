// Command package-manager is a precondition hook: no package manager is
// running or left unfinished.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
	"github.com/matchory/reboot-orchestrator/internal/sysd/dbus"
)

func main() {
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), `Usage: package-manager

Exits 75 while dpkg holds its lock or apt-daily-upgrade.service runs, 1 when
dpkg was interrupted or left a package unfinished, 0 otherwise.

No settings.
`)
	}
	flag.Parse()
	ctx := context.Background()
	os.Exit(run(ctx, os.Getenv, "/", activeUnits, os.Stderr))
}

func activeUnits(ctx context.Context, units []string) ([]string, error) {
	sys, err := dbus.New(ctx, nil)
	if err != nil {
		return nil, err
	}
	return sys.ActiveUnits(ctx, units)
}

func run(ctx context.Context, getenv func(string) string, root string, active func(context.Context, []string) ([]string, error), stderr io.Writer) int {
	code, reason := check(ctx, root, active)
	return hookexit.Finish(code, reason, getenv, stderr)
}
