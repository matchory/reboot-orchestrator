// Command alertmanager-silence is a drain hook: it silences the host's alerts
// in Alertmanager during the reboot.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
	"github.com/matchory/reboot-orchestrator/contrib/internal/httpapi"
)

const requestTimeout = 30 * time.Second

func main() {
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), `Usage: alertmanager-silence drain|restore

drain creates a silence for the host's alerts; restore expires it after an
aborted attempt, or ends it ALERTMANAGER_SILENCE_GRACE from now after a
reboot. Exits 1 when Alertmanager cannot be reached.

Environment:
  ALERTMANAGER_URL               Alertmanager's URL; user info is sent as basic auth (required)
  ALERTMANAGER_MATCHERS          label matchers, instance=~"%H(:[0-9]+)?"; %H is the host name (required)
  ALERTMANAGER_SILENCE_DURATION  longest the silence lasts, a systemd time span (default 2h)
  ALERTMANAGER_SILENCE_GRACE     how long it lasts after the reboot (default 15m)
`)
	}
	flag.Parse()
	host, _ := os.Hostname()
	os.Exit(run(context.Background(), flag.Args(), os.Getenv, host, os.Stderr))
}

func run(ctx context.Context, args []string, getenv func(string) string, host string, stderr io.Writer) int {
	finish := func(code int, reason string) int { return hookexit.Finish(code, reason, getenv, stderr) }
	if len(args) != 1 || args[0] != "drain" && args[0] != "restore" {
		return finish(hookexit.Fail, "usage: alertmanager-silence drain or restore")
	}
	s, err := loadSettings(getenv, host)
	if err != nil {
		return finish(hookexit.Fail, err.Error())
	}
	stateDir := getenv("STATE_DIRECTORY")
	if stateDir == "" {
		return finish(hookexit.Fail, "STATE_DIRECTORY is not set")
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if args[0] == "drain" {
		return finish(drain(ctx, s, stateDir, time.Now()))
	}
	return finish(restore(ctx, s, stateDir, getenv("REBOOT_ORCHESTRATOR_RESTORE"), time.Now()))
}

func loadSettings(getenv func(string) string, host string) (settings, error) {
	u, err := httpapi.ParseURL("ALERTMANAGER_URL", getenv("ALERTMANAGER_URL"))
	if err != nil {
		return settings{}, err
	}
	raw := getenv("ALERTMANAGER_MATCHERS")
	if raw == "" {
		// An empty list would silence every alert in the fleet.
		return settings{}, errors.New("ALERTMANAGER_MATCHERS: required")
	}
	if host == "" && strings.Contains(raw, "%H") {
		// %H would expand to "" and could match every host.
		return settings{}, errors.New("ALERTMANAGER_MATCHERS: %H is used but the host name is unknown")
	}
	ms, err := parseMatchers(raw, host)
	if err != nil {
		return settings{}, fmt.Errorf("ALERTMANAGER_MATCHERS: %v", err)
	}
	dur, err := hookexit.EnvDuration(getenv, "ALERTMANAGER_SILENCE_DURATION", 2*time.Hour)
	if err != nil {
		return settings{}, fmt.Errorf("ALERTMANAGER_SILENCE_DURATION: %v", err)
	}
	grace, err := hookexit.EnvDuration(getenv, "ALERTMANAGER_SILENCE_GRACE", 15*time.Minute)
	if err != nil {
		return settings{}, fmt.Errorf("ALERTMANAGER_SILENCE_GRACE: %v", err)
	}
	return settings{URL: u, Matchers: ms, Host: host, Duration: dur, Grace: grace, HTTP: http.DefaultClient}, nil
}
