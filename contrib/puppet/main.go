// Command puppet is a precondition hook: Puppet's last run is fresh and clean.
package main

import (
	"flag"
	"fmt"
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
	maxAge, err := hookexit.EnvDuration(os.Getenv, "PUPPET_MAX_AGE", 2*time.Hour)
	if err != nil {
		os.Exit(hookexit.Finish(hookexit.Fail, "PUPPET_MAX_AGE: "+err.Error(), os.Getenv, os.Stderr))
	}
	code, reason := check("/", time.Now(), maxAge)
	os.Exit(hookexit.Finish(code, reason, os.Getenv, os.Stderr))
}
