//go:build integration

package integration

import (
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

const (
	debPath  = "/reboot-orchestrator.deb"
	confPath = "/etc/reboot-orchestrator/reboot-orchestrator.conf"
	timerLn  = "/etc/systemd/system/timers.target.wants/reboot-orchestrator.timer"
)

// The package tests run in a fresh container after `apt install` of the
// built .deb (see run.sh), in source order: TestRemoveCleansUp comes last.

// execOut is shOut that also reports failure.
func execOut(script string) (string, error) {
	out, err := exec.Command("bash", "-c", script).CombinedOutput()
	return string(out), err
}

func isEnabled(t *testing.T, unit string) string {
	t.Helper()
	// is-enabled exits non-zero for "disabled"; the state is on stdout.
	return strings.TrimSpace(shOut("systemctl is-enabled " + unit + " 2>/dev/null || true"))
}

func TestCommandIsRebootctl(t *testing.T) {
	sh(t, "test -x /usr/bin/rebootctl")
	if err := exec.Command("test", "-e", "/usr/bin/reboot-orchestrator").Run(); err == nil {
		t.Error("/usr/bin/reboot-orchestrator still exists")
	}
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
	if got := strings.TrimSpace(sh(t, "rebootctl verify")); got != "ok" {
		t.Fatalf("verify printed %q", got)
	}
}

func TestRestoreAndHealthCheckDoNotDelayBoot(t *testing.T) {
	for _, u := range []string{"reboot-orchestrator-restore.service", "reboot-orchestrator-health-check.service"} {
		if got := strings.TrimSpace(sh(t, "systemctl show -p Type --value "+u)); got != "exec" {
			t.Errorf("%s Type = %q, want exec", u, got)
		}
	}
	// A recorded drain whose restore takes 30s: starting the service returns
	// at once instead of holding up multi-user.target.
	st := state.Open(paths.Paths{})
	rec := state.DrainRecord{Hook: "slow.hook", Restore: sysd.ExecSpec{
		Unit:    hook.TransientUnitName(hook.Drain, "restore", "slow.hook"),
		Argv:    []string{"/bin/sleep", "30"},
		Timeout: time.Minute,
	}}
	if err := st.AddDrain(rec); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		shOut("systemctl stop reboot-orchestrator-restore.service 'reboot-orchestrator-drain-*'; systemctl reset-failed 'reboot-orchestrator-*'")
		st.RemoveDrain("slow.hook")
	})
	begin := time.Now()
	sh(t, "systemctl start reboot-orchestrator-restore.service")
	if d := time.Since(begin); d > 10*time.Second {
		t.Fatalf("start took %s", d)
	}
	if got := strings.TrimSpace(sh(t, "systemctl is-active reboot-orchestrator-restore.service")); got != "active" {
		t.Fatalf("restore service %q while its restore runs", got)
	}
}

func TestReinstallKeepsOperatorState(t *testing.T) {
	orig, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		shOut("systemctl disable --now reboot-orchestrator.timer")
		os.WriteFile(confPath, orig, 0o644)
	})
	sh(t, "systemctl enable --now reboot-orchestrator.timer")
	edited := append(append([]byte{}, orig...), "\n# local edit\n"...)
	if err := os.WriteFile(confPath, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	since := func(unit string) string {
		return strings.TrimSpace(sh(t, "systemctl show -p ActiveEnterTimestampMonotonic --value "+unit))
	}
	timerSince, runSince := since("reboot-orchestrator.timer"), since("reboot-orchestrator.service")

	sh(t, "DEBIAN_FRONTEND=noninteractive apt-get install --reinstall -y "+debPath)

	if got := isEnabled(t, "reboot-orchestrator.timer"); got != "enabled" {
		t.Errorf("timer is-enabled = %q after reinstall", got)
	}
	if got := since("reboot-orchestrator.timer"); got != timerSince {
		t.Errorf("timer restarted: %s -> %s", timerSince, got)
	}
	if got := since("reboot-orchestrator.service"); got != runSince {
		t.Errorf("run service started: %s -> %s", runSince, got)
	}
	got, err := os.ReadFile(confPath)
	if err != nil || string(got) != string(edited) {
		t.Errorf("conffile changed by reinstall: %v\n%s", err, got)
	}
	for _, u := range []string{"reboot-orchestrator-metrics.timer", "reboot-orchestrator-restore.service", "reboot-orchestrator-health-check.service"} {
		if got := isEnabled(t, u); got != "enabled" {
			t.Errorf("%s is-enabled = %q after reinstall", u, got)
		}
	}
}

func TestRemoveRefusedWhileRunInProgress(t *testing.T) {
	writeFile(t, "/etc/systemd/system/reboot-orchestrator.service.d/slow.conf", "[Service]\nExecStart=\nExecStart=/bin/sleep 120\n")
	t.Cleanup(func() {
		shOut("systemctl stop reboot-orchestrator.service; rm -rf /etc/systemd/system/reboot-orchestrator.service.d; systemctl daemon-reload")
	})
	sh(t, "systemctl daemon-reload && systemctl start --no-block reboot-orchestrator.service")
	if got := strings.TrimSpace(sh(t, "systemctl show -p ActiveState --value reboot-orchestrator.service")); got != "activating" {
		t.Fatalf("run service %q, want activating", got)
	}
	// apt removes the dependent contrib packages before dpkg refuses the core one.
	t.Cleanup(func() { shOut("DEBIAN_FRONTEND=noninteractive apt-get install -y /debs/*.deb") })
	out, err := execOut("DEBIAN_FRONTEND=noninteractive apt-get remove -y reboot-orchestrator")
	if err == nil || !strings.Contains(out, "a reboot run or restore is in progress; retry later") {
		t.Fatalf("remove while running: err %v\n%s", err, out)
	}
	if got := shOut("dpkg-query -W -f='${Status}' reboot-orchestrator"); got != "install ok installed" {
		t.Fatalf("package status %q", got)
	}
	if got := strings.TrimSpace(sh(t, "systemctl show -p ActiveState --value reboot-orchestrator.service")); got != "activating" {
		t.Fatalf("run service %q after refused remove, want activating", got)
	}
}

func TestRemoveCleansUp(t *testing.T) {
	sh(t, "systemctl enable --now reboot-orchestrator.timer")
	// The contrib packages depend on the core one; purge them first.
	sh(t, "DEBIAN_FRONTEND=noninteractive apt-get purge -y reboot-orchestrator-puppet reboot-orchestrator-docker reboot-orchestrator-prometheus reboot-orchestrator-logged-in-users")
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
	// d-s-h leaves the removed units masked, which is not enabled.
	for _, l := range strings.Split(shOut("systemctl list-unit-files 'reboot-orchestrator*' --no-legend --no-pager"), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[1] != "masked" {
			t.Errorf("unit file remains: %s", l)
		}
	}
	if _, err := os.Lstat(timerLn); err == nil {
		t.Error("operator's enable symlink of the timer remains")
	}
	if got := strings.TrimSpace(shOut("systemctl is-active reboot-orchestrator-metrics.timer || true")); got == "active" {
		t.Error("metrics timer still active after remove")
	}
}

func TestReinstallAfterRemoveRestoresState(t *testing.T) {
	sh(t, "DEBIAN_FRONTEND=noninteractive apt-get install -y "+debPath)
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
}
