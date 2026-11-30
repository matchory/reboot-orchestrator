//go:build e2e

// Package e2e drives a real reboot of a QEMU guest over SSH (see run.sh).
package e2e

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeLock answers every FleetLock request with 200 and records its path.
type fakeLock struct {
	mu   sync.Mutex
	seen []string
}

func (f *fakeLock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.Header.Get("fleet-lock-protocol") != "true" {
		http.Error(w, "not a FleetLock request", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.seen = append(f.seen, r.URL.Path)
	f.mu.Unlock()
}

func (f *fakeLock) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.seen)
}

type guest struct {
	port, key string
}

// run executes script through bash on the guest, with stdin as its input. It
// returns stdout alone, so stray sudo or ssh warnings cannot spoil a
// comparison, and stdout plus stderr on failure.
func (g guest) run(script string, stdin []byte) (string, error) {
	cmd := exec.Command("ssh", "-p", g.port, "-i", g.key,
		"-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR",
		"-o", "ConnectTimeout=5", "-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=3",
		"e2e@127.0.0.1", "bash", "-c", shellQuote(script))
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(stdin), &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String() + stderr.String(), err
	}
	return stdout.String(), nil
}

func (g guest) must(t *testing.T, script string) string {
	t.Helper()
	out, err := g.run(script, nil)
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return out
}

func (g guest) put(t *testing.T, path string, content []byte) {
	t.Helper()
	script := fmt.Sprintf("sudo install -d %s && sudo tee %s >/dev/null", shellQuote(dir(path)), shellQuote(path))
	if out, err := g.run(script, content); err != nil {
		t.Fatalf("write %s: %v\n%s", path, err, out)
	}
}

func dir(path string) string { return path[:strings.LastIndex(path, "/")] }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// poll calls f every few seconds until it returns true or d has passed.
func poll(d time.Duration, f func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(3 * time.Second) {
		if f() {
			return true
		}
	}
	return f()
}

func env(t *testing.T, name string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Fatalf("%s is not set", name)
	}
	return v
}

func TestRebootLifecycle(t *testing.T) {
	g := guest{port: env(t, "E2E_SSH_PORT"), key: env(t, "E2E_SSH_KEY")}
	deb, err := os.ReadFile(env(t, "E2E_DEB"))
	if err != nil {
		t.Fatal(err)
	}

	lock := &fakeLock{}
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: lock}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	port := ln.Addr().(*net.TCPAddr).Port

	if !poll(5*time.Minute, func() bool { _, err := g.run("true", nil); return err == nil }) {
		t.Fatal("SSH did not come up")
	}
	// Exit 2 is "done, with recoverable errors", which newer cloud-init reports
	// for harmless image quirks.
	g.must(t, "rc=0; cloud-init status --wait >/dev/null || rc=$?; [ $rc -eq 0 ] || [ $rc -eq 2 ]")

	g.put(t, "/tmp/reboot-orchestrator.deb", deb)
	g.must(t, "sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -o DPkg::Lock::Timeout=300 /tmp/reboot-orchestrator.deb")

	g.put(t, "/etc/reboot-orchestrator/hooks/marker.hook", []byte(`[Hook]
Description=Record drain and restore
Phase=drain
ExecStart=/bin/sh -c 'echo drain >> /var/lib/e2e-markers'
ExecRestore=/bin/sh -c 'echo restore >> /var/lib/e2e-markers'
`))
	g.put(t, "/etc/reboot-orchestrator/reboot-orchestrator.conf.d/e2e.conf", fmt.Appendf(nil, `[Reboot]
PreRebootDelaySec=1s

[FleetLock]
URL=http://10.0.2.2:%d

[Metrics]
TextfileDirectory=/var/lib/e2e-textfile
`, port))
	g.must(t, "sudo install -d /var/lib/e2e-textfile && sudo reboot-orchestrator verify")
	// A timer run overlapping the one below ends blocked on the run lock.
	g.must(t, "sudo systemctl daemon-reload && sudo systemctl enable --now reboot-orchestrator.timer")
	g.must(t, "sudo touch /run/reboot-required")
	bootID := g.must(t, "cat /proc/sys/kernel/random/boot_id")

	// The SSH session dies with the reboot, so the exit status says nothing.
	runOut, _ := g.run("sudo reboot-orchestrator run --ignore-maintenance-window", nil)
	t.Logf("run:\n%s", runOut)
	// Taken before the guest is back: a fast health check's steady-state
	// must not count as before the reboot.
	beforeReboot := lock.requests()

	var newID string
	if !poll(5*time.Minute, func() bool {
		out, err := g.run("cat /proc/sys/kernel/random/boot_id", nil)
		newID = out
		return err == nil && out != bootID
	}) {
		status, _ := g.run("sudo reboot-orchestrator status; sudo journalctl -b -u 'reboot-orchestrator*' --no-pager | tail -n 100", nil)
		t.Fatalf("guest did not reboot (boot_id %q)\n%s", strings.TrimSpace(newID), status)
	}

	const healthFile = "/var/lib/e2e-textfile/reboot-orchestrator-health-check.prom"
	if !poll(10*time.Minute, func() bool {
		out, err := g.run("cat "+healthFile, nil)
		return err == nil && strings.Contains(out, "reboot_orchestrator_health_check_success 1\n") &&
			slices.Contains(lock.requests()[len(beforeReboot):], "/v1/steady-state")
	}) {
		out, _ := g.run("cat "+healthFile+"; sudo reboot-orchestrator status; systemctl --failed --no-pager; sudo journalctl -b -u 'reboot-orchestrator*' --no-pager | tail -n 100", nil)
		t.Fatalf("no successful health check and steady-state after the reboot; FleetLock requests %v\n%s", lock.requests(), out)
	}

	if !slices.Contains(beforeReboot, "/v1/pre-reboot") || slices.Contains(beforeReboot, "/v1/steady-state") {
		t.Errorf("FleetLock requests before the reboot = %v, want /v1/pre-reboot and no /v1/steady-state", beforeReboot)
	}
	if got := g.must(t, "sudo cat /var/lib/e2e-markers"); got != "drain\nrestore\n" {
		t.Errorf("markers = %q, want %q", got, "drain\nrestore\n")
	}
	// The guest clears its lock record only after the steady-state's 200.
	wants := []string{"pending restores: none\n", "fleet lock: not held\n"}
	var status string
	if !poll(30*time.Second, func() bool {
		status, _ = g.run("sudo reboot-orchestrator status", nil)
		return !slices.ContainsFunc(wants, func(w string) bool { return !strings.Contains(status, w) })
	}) {
		t.Errorf("status lacks %q:\n%s", wants, status)
	}
}
