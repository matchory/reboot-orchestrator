//go:build integration

// Package integration runs inside a container with systemd as PID 1, as root,
// with the binary installed at /usr/bin/rebootctl (see run.sh).
package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/cmdline"
	"github.com/matchory/reboot-orchestrator/internal/fleetlock"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
	sysdbus "github.com/matchory/reboot-orchestrator/internal/sysd/dbus"
)

const (
	unitDir   = "/etc/systemd/system"
	hookDir   = "/etc/reboot-orchestrator/hooks"
	preTarget = "reboot-orchestrator-precondition.target"
)

func newSys(t *testing.T) sysd.Systemd {
	t.Helper()
	s, err := sysdbus.New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func sh(t *testing.T, script string) string {
	t.Helper()
	out, err := exec.Command("bash", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return string(out)
}

// shOut runs script and returns its output, ignoring failure.
func shOut(script string) string {
	out, _ := exec.Command("bash", "-c", script).CombinedOutput()
	return string(out)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(path) })
}

// unit installs a unit file and removes it, stopped and disabled, afterwards.
func unit(t *testing.T, name, content string) {
	t.Helper()
	writeFile(t, filepath.Join(unitDir, name), content)
	sh(t, "systemctl daemon-reload")
	t.Cleanup(func() {
		exec.Command("systemctl", "kill", "--signal=KILL", name).Run()
		exec.Command("systemctl", "stop", name).Run()
		exec.Command("systemctl", "disable", name).Run()
		os.Remove(filepath.Join(unitDir, name))
		exec.Command("systemctl", "daemon-reload").Run()
		exec.Command("systemctl", "reset-failed").Run()
	})
}

func noProcess(t *testing.T, pattern string) {
	t.Helper()
	if out, err := exec.Command("pgrep", "-af", pattern).Output(); err == nil {
		t.Fatalf("process left: %s", out)
	}
}

// dryRun runs the installed binary with a reboot required.
func dryRun(t *testing.T) string {
	t.Helper()
	writeFile(t, "/run/reboot-required", "")
	out, err := exec.Command("/usr/bin/rebootctl", "run", "--dry-run", "--ignore-maintenance-window").CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	return string(out)
}

func TestTransientArgvVerbatim(t *testing.T) {
	argv, err := cmdline.Split(`/bin/sh -c 'printf "%s|%s|%s" "$1" "$2" "$3" > /tmp/argv' sh '$HOME' "100%" 'a\b'`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove("/tmp/argv") })
	res, err := newSys(t).RunTransient(context.Background(), sysd.ExecSpec{Unit: "reboot-orchestrator-test-argv.service", Argv: argv, Timeout: 30 * time.Second})
	if err != nil || res != (sysd.ExecResult{}) {
		t.Fatalf("got %+v, %v", res, err)
	}
	got, err := os.ReadFile("/tmp/argv")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `$HOME|100%|a\b` {
		t.Fatalf("got %q", got)
	}
}

func TestTransientSpecApplied(t *testing.T) {
	writeFile(t, "/tmp/hook.env", "FROM_FILE=yes\n")
	t.Cleanup(func() { os.RemoveAll("/var/lib/reboot-orchestrator/hooks/spec.hook"); os.Remove("/tmp/spec") })
	argv := []string{"/bin/sh", "-c", `echo "$(id -un):$(id -gn):$FROM_FILE:$FROM_SPEC:$STATE_DIRECTORY" > /tmp/spec`}
	res, err := newSys(t).RunTransient(context.Background(), sysd.ExecSpec{
		Unit: "reboot-orchestrator-test-spec.service", Argv: argv, Timeout: 30 * time.Second,
		Env: []string{"FROM_SPEC=yes"}, EnvironmentFile: "/tmp/hook.env", User: "nobody", Group: "nogroup",
		StateDirectory: "reboot-orchestrator/hooks/spec.hook",
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("got %+v, %v", res, err)
	}
	got, _ := os.ReadFile("/tmp/spec")
	if want := "nobody:nogroup:yes:yes:/var/lib/reboot-orchestrator/hooks/spec.hook\n"; string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestReasonFileWritableByHookUser(t *testing.T) {
	t.Run("hook", func(t *testing.T) {
		writeFile(t, filepath.Join(hookDir, "x.hook"), "[Hook]\nPhase=precondition\nUser=nobody\n"+
			`ExecStart=/bin/sh -c 'echo "hook says no" > "$REBOOT_ORCHESTRATOR_REASON_FILE"; exit 1'`+"\n")
		if out := dryRun(t); !strings.Contains(out, "precondition x.hook: hook says no") {
			t.Fatalf("output:\n%s", out)
		}
	})
	t.Run("target member", func(t *testing.T) {
		unit(t, preTarget, "[Unit]\nRefuseManualStart=yes\n")
		unit(t, "member.service", "[Service]\nType=oneshot\nUser=nobody\n"+
			`ExecStart=/bin/sh -c 'echo "member says no" > /run/reboot-orchestrator/reason/member.service; exit 1'`+
			"\n[Install]\nWantedBy="+preTarget+"\n")
		sh(t, "systemctl enable member.service")
		if out := dryRun(t); !strings.Contains(out, "precondition member.service: member says no") {
			t.Fatalf("output:\n%s", out)
		}
	})
}

func TestTransientTimeoutKills(t *testing.T) {
	start := time.Now()
	res, err := newSys(t).RunTransient(context.Background(), sysd.ExecSpec{
		Unit: "reboot-orchestrator-test-timeout.service", Argv: []string{"/bin/sleep", "60"}, Timeout: 2 * time.Second,
	})
	if err != nil || !res.TimedOut {
		t.Fatalf("got %+v, %v", res, err)
	}
	if d := time.Since(start); d > 30*time.Second {
		t.Fatalf("took %s", d)
	}
	noProcess(t, "sleep 60")
}

func TestTransientCancelStops(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	const name = "reboot-orchestrator-test-cancel.service"
	_, err := newSys(t).RunTransient(ctx, sysd.ExecSpec{Unit: name, Argv: []string{"/bin/sleep", "61"}, Timeout: time.Minute})
	if err == nil {
		t.Fatal("no error")
	}
	noProcess(t, "sleep 61")
	if out, _ := exec.Command("systemctl", "is-active", name).Output(); strings.TrimSpace(string(out)) != "inactive" {
		t.Fatalf("unit %s", out)
	}
}

func TestNoFailedUnitsLeft(t *testing.T) {
	s := newSys(t)
	res, err := s.RunTransient(context.Background(), sysd.ExecSpec{
		Unit: "reboot-orchestrator-test-exit3.service", Argv: []string{"/bin/sh", "-c", "exit 3"}, Timeout: 30 * time.Second,
	})
	if err != nil || res != (sysd.ExecResult{ExitCode: 3}) {
		t.Fatalf("got %+v, %v", res, err)
	}
	if out := sh(t, "systemctl list-units --failed --plain --no-legend 'reboot-orchestrator-*'"); strings.TrimSpace(out) != "" {
		t.Fatalf("failed units: %s", out)
	}
	// The name is free again for the next run.
	if res, err := s.RunTransient(context.Background(), sysd.ExecSpec{
		Unit: "reboot-orchestrator-test-exit3.service", Argv: []string{"/bin/true"}, Timeout: 30 * time.Second,
	}); err != nil || res.ExitCode != 0 {
		t.Fatalf("second run: %+v, %v", res, err)
	}
}

func TestStartUnitWait(t *testing.T) {
	s := newSys(t)
	unit(t, "fails.service", "[Service]\nType=oneshot\nUser=nobody\nExecStart=/bin/sh -c 'exit 3'\n")
	u, err := s.StartUnitWait(context.Background(), "fails.service")
	if err != nil {
		t.Fatal(err)
	}
	if u.Result != "exit-code" || u.ExecMainStatus != 3 || u.ActiveState != "failed" || u.RemainAfterExit || u.User != "nobody" || u.Type != "oneshot" {
		t.Fatalf("got %+v", u)
	}
	if err := s.ResetFailed(context.Background(), "fails.service"); err != nil {
		t.Fatal(err)
	}
	if out, _ := exec.Command("systemctl", "is-failed", "fails.service").Output(); strings.TrimSpace(string(out)) == "failed" {
		t.Fatal("still failed")
	}

	unit(t, "stays.service", "[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/bin/true\n")
	u, err = s.StartUnitWait(context.Background(), "stays.service")
	if err != nil || u.Result != "success" || u.ExecMainStatus != 0 || u.ActiveState != "active" || !u.RemainAfterExit || u.User != "" {
		t.Fatalf("got %+v, %v", u, err)
	}

	unit(t, "requires-missing.service", "[Unit]\nRequires=no-such-unit.service\nAfter=no-such-unit.service\n[Service]\nType=oneshot\nExecStart=/bin/true\n")
	if _, err := s.StartUnitWait(context.Background(), "requires-missing.service"); err == nil || strings.Contains(err.Error(), "job ") {
		t.Fatalf("enqueue error: got %v", err)
	}

	unit(t, "broken-dep.service", "[Service]\nType=oneshot\nExecStart=/bin/false\n")
	unit(t, "needs-dep.service", "[Unit]\nRequires=broken-dep.service\nAfter=broken-dep.service\n[Service]\nType=oneshot\nExecStart=/bin/true\n")
	if _, err := s.StartUnitWait(context.Background(), "needs-dep.service"); err == nil || !strings.Contains(err.Error(), "job dependency") {
		t.Fatalf("dependency job result: got %v", err)
	}
}

func TestTransientJobCanceled(t *testing.T) {
	const name = "reboot-orchestrator-test-queued.service"
	// The transient's start job waits behind slow's, so stopping it cancels the job before ExecStart.
	unit(t, "slow.service", "[Unit]\nBefore="+name+"\n[Service]\nType=oneshot\nExecStart=/bin/sleep 3\n")
	sh(t, "systemctl start --no-block slow.service")
	go func() {
		for range 200 {
			if out, _ := exec.Command("systemctl", "list-jobs", "--no-legend", name).Output(); strings.Contains(string(out), name) {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		exec.Command("systemctl", "stop", name).Run()
	}()
	res, err := newSys(t).RunTransient(context.Background(), sysd.ExecSpec{Unit: name, Argv: []string{"/bin/true"}, Timeout: 30 * time.Second})
	if err == nil || !strings.Contains(err.Error(), "job canceled") {
		t.Fatalf("got %+v, %v", res, err)
	}
}

func TestRebootRefusedWhileInhibited(t *testing.T) {
	// Before 257 logind ignores inhibitors held by the caller's own uid, so a
	// root-held one cannot be refused there; the runner's own check guards.
	fields := strings.Fields(sh(t, "systemctl --version"))
	if len(fields) < 2 {
		t.Fatalf("unexpected systemctl --version output: %q", fields)
	}
	if v, err := strconv.Atoi(fields[1]); err != nil || v < 257 {
		t.Skipf("systemd %s: logind lets root past its own block inhibitors before 257", fields[1])
	}
	cmd := exec.Command("systemd-inhibit", "--what=shutdown", "--mode=block", "--who=itest", "--why=reboot test", "sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	sh(t, "for i in $(seq 50); do systemd-inhibit --list --no-legend | grep -q itest && exit 0; sleep 0.1; done; exit 1")
	if err := newSys(t).Reboot(context.Background()); err == nil {
		t.Fatal("reboot not refused")
	}
}

// stopUnit is a long-running service that records when its stop began.
func stopUnit(name, extra string) string {
	return "[Unit]\n" + extra + "[Service]\nExecStart=/bin/sleep infinity\n" +
		"ExecStop=/bin/sh -c 'date +%%s%%N > /tmp/" + name + ".stop; sleep 1'\n"
}

func TestStopBatchOrdersByAfter(t *testing.T) {
	unit(t, "a.service", stopUnit("a", ""))
	unit(t, "b.service", stopUnit("b", "After=a.service\n"))
	unit(t, "idle.service", stopUnit("idle", ""))
	sh(t, "rm -f /tmp/a.stop /tmp/b.stop; systemctl start a.service b.service")
	stopped, err := newSys(t).StopBatch(context.Background(), []string{"a.service", "b.service", "idle.service"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(stopped)
	if !slices.Equal(stopped, []string{"a.service", "b.service"}) {
		t.Fatalf("stopped %q", stopped)
	}
	stamp := func(n string) int64 {
		b, err := os.ReadFile("/tmp/" + n + ".stop")
		if err != nil {
			t.Fatal(err)
		}
		v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if a, b := stamp("a"), stamp("b"); b >= a {
		t.Fatalf("b stopped at %d, not before a at %d", b, a)
	}
	if out := sh(t, "systemctl list-units --failed --plain --no-legend 'reboot-orchestrator-*'"); strings.TrimSpace(out) != "" {
		t.Fatalf("failed units: %s", out)
	}
}

func TestStopBatchFailureReported(t *testing.T) {
	t.Run("killed after TimeoutStopSec counts as stopped", func(t *testing.T) {
		unit(t, "hangs.service", "[Service]\nExecStart=/bin/sleep infinity\nExecStop=/bin/sleep 30\nTimeoutStopSec=1\n")
		sh(t, "systemctl start hangs.service")
		stopped, err := newSys(t).StopBatch(context.Background(), []string{"hangs.service"})
		if err != nil || !slices.Equal(stopped, []string{"hangs.service"}) {
			t.Fatalf("stopped %q, %v", stopped, err)
		}
	})
	t.Run("stop still under way is an error and counts as stopped", func(t *testing.T) {
		unit(t, "forever.service", "[Service]\nExecStart=/bin/sleep infinity\nExecStop=/bin/sleep infinity\nTimeoutStopSec=infinity\n")
		unit(t, "quick.service", stopUnit("quick", ""))
		sh(t, "systemctl start forever.service quick.service")
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		stopped, err := newSys(t).StopBatch(ctx, []string{"forever.service", "quick.service"})
		slices.Sort(stopped)
		if err == nil || !slices.Equal(stopped, []string{"forever.service", "quick.service"}) {
			t.Fatalf("stopped %q, %v", stopped, err)
		}
	})
}

func TestTargetWantsAndOneshot(t *testing.T) {
	unit(t, preTarget, "[Unit]\nRefuseManualStart=yes\n")
	unit(t, "check.service", "[Unit]\nDescription=Check things\nAfter=network.target\n[Service]\nType=oneshot\nExecStart=/bin/true\n[Install]\nWantedBy="+preTarget+"\n")
	sh(t, "systemctl enable check.service")
	s := newSys(t)
	wants, err := s.TargetWants(context.Background(), preTarget)
	if err != nil || !slices.Contains(wants, "check.service") {
		t.Fatalf("wants %q, %v", wants, err)
	}
	u, err := s.Unit(context.Background(), "check.service")
	if err != nil || u.Type != "oneshot" || u.Name != "check.service" || u.Description != "Check things" || !slices.Contains(u.After, "network.target") {
		t.Fatalf("got %+v, %v", u, err)
	}
	if _, err := s.Unit(context.Background(), "no-such-unit.service"); err == nil {
		t.Fatal("missing unit: no error")
	}
}

func TestInhibitorDetected(t *testing.T) {
	cmd := exec.Command("systemd-inhibit", "--what=shutdown", "--mode=block", "--who=itest", "--why=testing", "sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	s := newSys(t)
	for range 50 {
		is, err := s.Inhibitors(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range is {
			if i.Who == "itest" && i.Why == "testing" && sysd.BlocksShutdown(i) {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("inhibitor not listed")
}

func TestNodeIDMatchesSystemd(t *testing.T) {
	id, err := fleetlock.ReadMachineID(os.DirFS("/"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(strings.TrimSpace(sh(t, "systemd-id128 machine-id --app-specific=a3f1c27e5b8d4e09b6c1d2e3f4a5b6c7")), "-", "")
	if got := fleetlock.NodeID(id); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestQueries(t *testing.T) {
	s := newSys(t)
	ctx := context.Background()
	unit(t, "busy.service", "[Service]\nExecStart=/bin/sleep infinity\n")
	unit(t, "tick.timer", "[Timer]\nOnCalendar=hourly\n[Install]\nWantedBy=timers.target\n")
	unit(t, "tick.service", "[Service]\nExecStart=/bin/true\n")
	unit(t, "broken.service", "[Service]\nType=oneshot\nExecStart=/bin/false\n")
	sh(t, "systemctl start busy.service; systemctl start broken.service || true")

	if got, err := s.ActiveUnits(ctx, []string{"bus*.service"}); err != nil || !slices.Equal(got, []string{"busy.service"}) {
		t.Fatalf("active %q, %v", got, err)
	}
	if got, err := s.ActiveUnits(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("active without patterns %q, %v", got, err)
	}
	if on, err := s.TimerEnabledActive(ctx, "tick.timer"); err != nil || on {
		t.Fatalf("disabled timer: %v, %v", on, err)
	}
	sh(t, "systemctl enable --now tick.timer")
	if on, err := s.TimerEnabledActive(ctx, "tick.timer"); err != nil || !on {
		t.Fatalf("enabled timer: %v, %v", on, err)
	}
	if failed, err := s.FailedServices(ctx); err != nil || !slices.Contains(failed, "broken.service") {
		t.Fatalf("failed %q, %v", failed, err)
	}
	if err := s.StopUnit(ctx, "busy.service"); err != nil {
		t.Fatal(err)
	}
	if err := s.StartUnits(ctx, []string{"busy.service"}); err != nil {
		t.Fatal(err)
	}
	sh(t, "systemctl is-active -q busy.service")
	if err := s.StartUnits(ctx, []string{"busy.service", "broken.service"}); err == nil || !strings.Contains(err.Error(), "broken.service") || strings.Contains(err.Error(), "busy.service") {
		t.Fatalf("start with a failing unit: %v", err)
	}
	if _, err := s.NTPSynchronized(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestDryRunEndToEnd(t *testing.T) {
	writeFile(t, filepath.Join(hookDir, "ok.hook"), "[Hook]\nDescription=Always fine\nPhase=precondition\nExecStart=/bin/true\n")
	out := dryRun(t)
	if !strings.Contains(out, "  ok.hook — Always fine\n") || !strings.Contains(out, "would reboot\n") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestStartUnitsGivesUpOnHangingStart(t *testing.T) {
	unit(t, "slowstart.service", "[Service]\nExecStartPre=/bin/sleep infinity\nExecStart=/bin/sleep infinity\nTimeoutStartSec=infinity\n")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	begin := time.Now()
	err := newSys(t).StartUnits(ctx, []string{"slowstart.service"})
	if err == nil || !strings.Contains(err.Error(), "slowstart.service") {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(begin); d > 10*time.Second {
		t.Fatalf("returned after %v", d)
	}
}

func TestNotShuttingDown(t *testing.T) {
	if down, err := newSys(t).ShuttingDown(context.Background()); err != nil || down {
		t.Fatalf("shutting down = %v, %v", down, err)
	}
}

func TestTestHookDrainAndRestore(t *testing.T) {
	writeFile(t, "/etc/reboot-orchestrator/hooks/th.hook", `[Hook]
Phase=drain
ExecStart=/bin/sh -c 'touch "$STATE_DIRECTORY/drained"'
ExecRestore=/bin/sh -c 'touch "$STATE_DIRECTORY/restored-$REBOOT_ORCHESTRATOR_RESTORE"'
`)
	t.Cleanup(func() {
		os.Remove("/etc/reboot-orchestrator/hooks/th.hook")
		os.RemoveAll("/var/lib/reboot-orchestrator/hooks/th.hook")
	})
	if out := sh(t, "rebootctl test-hook th.hook"); !strings.Contains(out, "drain in effect") {
		t.Fatalf("drain: %s", out)
	}
	sh(t, "rebootctl test-hook th.hook --restore --after-boot")
	sh(t, "test -f /var/lib/reboot-orchestrator/hooks/th.hook/drained")
	sh(t, "test -f /var/lib/reboot-orchestrator/hooks/th.hook/restored-after-boot")
	if out := sh(t, "systemctl list-units --failed --plain --no-legend 'reboot-orchestrator-*'"); strings.TrimSpace(out) != "" {
		t.Fatalf("failed units: %s", out)
	}
}

// The images have no Python; skeleton.py runs in the unit tests.
func TestSkeletonsThroughTestHook(t *testing.T) {
	writeFile(t, "/tmp/skeleton-svc/service", `#!/bin/sh
d=$(dirname "$0")
case $1 in
is-drained) [ -e "$d/drained" ] ;;
is-up) true ;;
drain) touch "$d/drained" ;;
undrain) rm -f "$d/drained" ;;
esac
`)
	sh(t, "chmod 755 /tmp/skeleton-svc/service && install -D -m 0755 /examples/skeleton.sh /usr/local/libexec/skeleton")
	writeFile(t, "/etc/reboot-orchestrator/contrib/skeleton.env", "SKELETON_SERVICE=/tmp/skeleton-svc/service\nSKELETON_POLL=1\n")
	sh(t, "install -m 0644 /examples/skeleton.hook /etc/reboot-orchestrator/hooks/skeleton.hook")
	t.Cleanup(func() {
		os.Remove("/etc/reboot-orchestrator/hooks/skeleton.hook")
		os.RemoveAll("/var/lib/reboot-orchestrator/hooks/skeleton.hook")
		os.Remove("/usr/local/libexec/skeleton")
		os.RemoveAll("/tmp/skeleton-svc")
	})
	sh(t, "rebootctl test-hook skeleton.hook")
	sh(t, "test -e /tmp/skeleton-svc/drained")
	sh(t, "rebootctl test-hook skeleton.hook --restore --after-boot")
	sh(t, "test ! -e /tmp/skeleton-svc/drained")
}
