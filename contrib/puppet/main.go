// Command puppet is a precondition hook: Puppet's last run is fresh and clean.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

func main() {
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), `Usage: puppet

Exits 75 while a Puppet run is in progress, 1 when the last run is missing,
unreadable, too old or had failures, 0 otherwise.

Environment:
  PUPPET_MAX_AGE  oldest acceptable last run, a systemd time span (default 2h)
`)
	}
	flag.Parse()
	os.Exit(run(os.Getenv, "/", time.Now(), os.Stderr))
}

func run(getenv func(string) string, root string, now time.Time, stderr io.Writer) int {
	maxAge, err := hookexit.EnvDuration(getenv, "PUPPET_MAX_AGE", 2*time.Hour)
	if err != nil {
		return hookexit.Finish(hookexit.Fail, "PUPPET_MAX_AGE: "+err.Error(), getenv, stderr)
	}
	code, reason := check(root, now, maxAge)
	return hookexit.Finish(code, reason, getenv, stderr)
}
