//go:build integration

package integration

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The package tests run in a fresh container after `apt install` of the
// built .deb (see run.sh), in source order: TestRemoveCleansUp comes last.

func isEnabled(t *testing.T, unit string) string {
	t.Helper()
	// is-enabled exits non-zero for "disabled"; the state is on stdout.
	return strings.TrimSpace(shOut("systemctl is-enabled " + unit + " 2>/dev/null || true"))
}

func TestInstallLeavesTimerDisabled(t *testing.T) {
	for unit, want := range map[string]string{
		"reboot-orchestrator.timer":                "disabled",
		"reboot-orchestrator-metrics.timer":        "enabled",
		"reboot-orchestrator-restore.service":      "enabled",
		"reboot-orchestrator-health-check.service": "enabled",
	} {
		if got := isEnabled(t, unit); got != want {
			t.Errorf("%s: is-enabled = %q, want %q", unit, got, want)
		}
	}
	if got := strings.TrimSpace(shOut("systemctl is-active reboot-orchestrator-metrics.timer || true")); got != "active" {
		t.Errorf("metrics timer is-active = %q, want active", got)
	}
	if got := strings.TrimSpace(shOut("systemctl is-active reboot-orchestrator.timer || true")); got == "active" {
		t.Error("reboot-orchestrator.timer is active after install")
	}
}

func TestGeneratorDropinPresent(t *testing.T) {
	out := sh(t, "systemctl cat reboot-orchestrator.timer")
	if !strings.Contains(out, "OnCalendar=*-*-* 01:00:00 UTC") {
		t.Fatalf("no generated OnCalendar in:\n%s", out)
	}
}

func TestTimerEnableShowsNextElapse(t *testing.T) {
	t.Cleanup(func() { shOut("systemctl disable --now reboot-orchestrator.timer") })
	sh(t, "systemctl enable --now reboot-orchestrator.timer")
	out := sh(t, "systemctl list-timers reboot-orchestrator.timer --no-pager")
	m := regexp.MustCompile(`\d{4}-\d{2}-\d{2} (\d{2}):\d{2}:\d{2} UTC`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no UTC next elapse in:\n%s", out)
	}
	// The container runs in UTC; the window starts at 01:00 and
	// RandomizedDelaySec (default under 3h) is added at timer start.
	if h, _ := strconv.Atoi(m[1]); h < 1 || h >= 4 {
		t.Fatalf("next elapse hour %d outside [01:00, 04:00):\n%s", h, out)
	}
}

func TestVerifyCleanInstall(t *testing.T) {
	if got := strings.TrimSpace(sh(t, "reboot-orchestrator verify")); got != "ok" {
		t.Fatalf("verify printed %q", got)
	}
}

func TestRemoveCleansUp(t *testing.T) {
	sh(t, "DEBIAN_FRONTEND=noninteractive apt-get remove -y reboot-orchestrator")
	for _, u := range []string{
		"reboot-orchestrator.timer",
		"reboot-orchestrator-metrics.timer",
		"reboot-orchestrator-restore.service",
		"reboot-orchestrator-health-check.service",
	} {
		if got := isEnabled(t, u); strings.HasPrefix(got, "enabled") {
			t.Errorf("%s still %q after remove", u, got)
		}
	}
	if out := shOut("systemctl list-unit-files 'reboot-orchestrator*' --no-legend --no-pager"); strings.TrimSpace(out) != "" {
		t.Errorf("unit files remain:\n%s", out)
	}
	if got := strings.TrimSpace(shOut("systemctl is-active reboot-orchestrator-metrics.timer || true")); got == "active" {
		t.Error("metrics timer still active after remove")
	}
}
