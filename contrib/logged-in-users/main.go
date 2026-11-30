// Command logged-in-users is a precondition hook: a reboot waits while anyone
// is logged in.
package main

import (
	"context"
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
		fmt.Fprint(flag.CommandLine.Output(), `Usage: logged-in-users

Exits 75 (try again later) while an interactive login session exists, and
tells the logged-in users with wall (not in a dry run). Creating
/run/reboot-orchestrator/allow-logged-in-users lets the reboot proceed anyway.
Exits 1 when logind cannot be queried.
`)
	}
	flag.Parse()
	wall := func(msg string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, "wall", msg).Run()
	}
	os.Exit(run(os.Getenv, "/", logind{}, wall, os.Stderr))
}

func run(getenv func(string) string, root string, l sessionLister, wall func(string) error, stderr io.Writer) int {
	if getenv("REBOOT_ORCHESTRATOR_DRY_RUN") == "1" {
		wall = func(string) error { return nil }
	}
	code, reason := check(context.Background(), root, l, wall)
	return hookexit.Finish(code, reason, getenv, stderr)
}
