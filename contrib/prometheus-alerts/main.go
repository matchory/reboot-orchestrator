// Command prometheus-alerts is a precondition hook: no matching alert is firing.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

func main() {
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), `Usage: prometheus-alerts

Defers the reboot (exit 75) while an alert matching the selector is firing, and
exits 1 when Prometheus cannot be queried.

Environment:
  PROMETHEUS_URL             base URL, http or https; user:password is sent as
                             basic auth (required)
  PROMETHEUS_ALERT_SELECTOR  label matchers, %H is the hostname (required)
  PROMETHEUS_ALERT_IGNORE    alertname regex to ignore (default RebootOrchestrator.*)
`)
	}
	flag.Parse()
	host, err := os.Hostname()
	if err != nil {
		os.Exit(hookexit.Finish(hookexit.Fail, "hostname: "+err.Error(), os.Getenv, os.Stderr))
	}
	os.Exit(run(os.Getenv, host, os.Stderr))
}

func run(getenv func(string) string, hostname string, stderr io.Writer) int {
	s, err := loadSettings(getenv, hostname)
	if err != nil {
		return hookexit.Finish(hookexit.Fail, err.Error(), getenv, stderr)
	}
	code, reason := check(context.Background(), http.DefaultClient, s)
	return hookexit.Finish(code, reason, getenv, stderr)
}
