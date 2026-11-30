//go:build integration

package integration

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// run.sh installs the contrib helpers next to the core binary.
func TestLoggedInUsersNoSessions(t *testing.T) {
	out, err := exec.Command("/usr/libexec/reboot-orchestrator/logged-in-users").CombinedOutput()
	if err != nil {
		var ee *exec.ExitError
		code := -1
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		t.Fatalf("exit %d: %s", code, out)
	}
}

// The tests below run in the package container, where the contrib .debs are
// installed beside the core one.

func TestContribHooksInstalled(t *testing.T) {
	for _, n := range []string{"puppet", "docker", "prometheus-alerts", "logged-in-users"} {
		sh(t, "test -f /usr/lib/reboot-orchestrator/hooks/"+n+".hook")
		sh(t, "test -x /usr/libexec/reboot-orchestrator/"+n)
	}
}

func TestContribDryRunListsHooks(t *testing.T) {
	sh(t, "touch /run/reboot-required")
	t.Cleanup(func() { os.Remove("/run/reboot-required") })
	// Exit status is not zero: the puppet hook blocks, the container has no Puppet.
	out := shOut("reboot-orchestrator run --dry-run --ignore-maintenance-window")
	for _, want := range []string{
		"  puppet.hook — Puppet's last run is fresh and clean",
		"  docker.hook — ",
		"  logged-in-users.hook — ",
		"  skipped: prometheus-alerts.hook (ConditionPathExists=/etc/reboot-orchestrator/contrib/prometheus-alerts.env)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run lacks %q:\n%s", want, out)
		}
	}
	last := out[strings.LastIndex(strings.TrimRight(out, "\n"), "\n")+1:]
	if !strings.HasPrefix(last, "would not reboot: blocked: ") {
		t.Errorf("last line %q, want prefix %q", last, "would not reboot: blocked: ")
	}
}

func TestVerifyWithContrib(t *testing.T) {
	if got := strings.TrimSpace(sh(t, "reboot-orchestrator verify")); got != "ok" {
		t.Fatalf("verify printed %q", got)
	}
}
