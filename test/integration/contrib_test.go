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
	for _, n := range []string{"puppet", "docker", "prometheus-alerts", "logged-in-users", "package-manager", "storage", "alertmanager-silence", "rabbitmq", "elasticsearch"} {
		sh(t, "test -f /usr/lib/reboot-orchestrator/hooks/"+n+".hook")
		sh(t, "test -x /usr/libexec/reboot-orchestrator/"+n)
	}
	// The rabbitmq helper serves a second hook.
	sh(t, "test -f /usr/lib/reboot-orchestrator/hooks/rabbitmq-drain.hook")
}

func TestContribDryRunListsHooks(t *testing.T) {
	sh(t, "touch /run/reboot-required")
	t.Cleanup(func() { os.Remove("/run/reboot-required") })
	// Exit status is not zero: the puppet hook blocks, the container has no Puppet.
	out := shOut("rebootctl run --dry-run --ignore-maintenance-window")
	for _, want := range []string{
		"  puppet.hook — Puppet's last run is fresh and clean",
		"  docker.hook — ",
		"  logged-in-users.hook — ",
		"  skipped: elasticsearch.hook (ConditionPathExists=/etc/reboot-orchestrator/contrib/elasticsearch.env)",
		"  skipped: rabbitmq.hook (ConditionPathExists=/usr/sbin/rabbitmq-upgrade)",
		"  skipped: rabbitmq-drain.hook (ConditionPathExists=/usr/sbin/rabbitmq-upgrade)",
		"  skipped: alertmanager-silence.hook (ConditionPathExists=/etc/reboot-orchestrator/contrib/alertmanager-silence.env)",
		"  storage.hook — No RAID or ZFS rebuild is running and nothing is degraded",
		"  package-manager.hook — No package manager is running or left unfinished",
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
	if got := strings.TrimSpace(sh(t, "rebootctl verify")); got != "ok" {
		t.Fatalf("verify printed %q", got)
	}
}
