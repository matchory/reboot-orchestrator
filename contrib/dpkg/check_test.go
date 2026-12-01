package main

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestMain doubles as a lock holder: a POSIX lock this process takes would be
// invisible to its own F_GETLK, so the holder must be another process.
func TestMain(m *testing.M) {
	if path := os.Getenv("HOLD_LOCK"); path != "" {
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			os.Exit(2)
		}
		if err := syscall.FcntlFlock(f.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK}); err != nil {
			os.Exit(3)
		}
		os.Stdout.WriteString("locked\n")
		bufio.NewReader(os.Stdin).ReadString('\n')
		os.Exit(0)
	}
	os.Exit(m.Run())
}

const fine = `Package: a
Status: install ok installed

Package: b
Status: hold ok installed

Package: c
Status: deinstall ok config-files

Package: d
Status: purge ok not-installed
`

func dpkgRoot(t *testing.T, status string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "var/lib/dpkg")
	for _, d := range []string{dir, filepath.Join(dir, "updates")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{"status": status, "lock": "", "lock-frontend": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func noneActive(context.Context, []string) ([]string, error) { return nil, nil }

func holdLock(t *testing.T, path string) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "HOLD_LOCK="+path)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Wait() })
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "locked\n" {
		t.Fatalf("holder: %q", line)
	}
}

func want(t *testing.T, code int, reason string, wantCode int, wantReason string) {
	t.Helper()
	if code != wantCode || reason != wantReason {
		t.Fatalf("got %d %q, want %d %q", code, reason, wantCode, wantReason)
	}
}

func TestLockHeldDefers(t *testing.T) {
	for _, name := range []string{"lock-frontend", "lock"} {
		root := dpkgRoot(t, fine)
		holdLock(t, filepath.Join(root, "var/lib/dpkg", name))
		code, reason := check(t.Context(), root, noneActive)
		want(t, code, reason, 75, "dpkg is running")
	}
}

func TestLockFreePasses(t *testing.T) {
	code, reason := check(t.Context(), dpkgRoot(t, fine), noneActive)
	want(t, code, reason, 0, "")
}

func TestNoLockFilesPasses(t *testing.T) {
	root := dpkgRoot(t, fine)
	os.Remove(filepath.Join(root, "var/lib/dpkg/lock"))
	os.Remove(filepath.Join(root, "var/lib/dpkg/lock-frontend"))
	code, reason := check(t.Context(), root, noneActive)
	want(t, code, reason, 0, "")
}

func TestUpgradeServiceDefers(t *testing.T) {
	var asked []string
	active := func(_ context.Context, units []string) ([]string, error) {
		asked = units
		return []string{"apt-daily-upgrade.service"}, nil
	}
	code, reason := check(t.Context(), dpkgRoot(t, fine), active)
	want(t, code, reason, 75, "apt-daily-upgrade.service is running")
	if strings.Join(asked, ",") != "apt-daily-upgrade.service" {
		t.Fatalf("asked %v", asked)
	}
}

func TestActiveErrorFails(t *testing.T) {
	active := func(context.Context, []string) ([]string, error) { return nil, errors.New("bus gone") }
	code, reason := check(t.Context(), dpkgRoot(t, fine), active)
	want(t, code, reason, 1, "listing active units: bus gone")
}

func TestUpdatesDirFails(t *testing.T) {
	root := dpkgRoot(t, fine)
	if err := os.WriteFile(filepath.Join(root, "var/lib/dpkg/updates/0001"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	code, reason := check(t.Context(), root, noneActive)
	want(t, code, reason, 1, "dpkg was interrupted; run dpkg --configure -a")
}

func TestHalfConfiguredFails(t *testing.T) {
	status := fine + `
Package: e
Status: install ok half-configured

Package: f
Status: install ok triggers-pending

Package: g
Status: install ok unpacked
`
	code, reason := check(t.Context(), dpkgRoot(t, status), noneActive)
	want(t, code, reason, 1, "dpkg left packages unfinished: e (half-configured), f (triggers-pending), g (unpacked)")
}

func TestManyUnfinishedNamesThree(t *testing.T) {
	var b strings.Builder
	for _, n := range []string{"p1", "p2", "p3", "p4", "p5"} {
		b.WriteString("Package: " + n + "\nStatus: install ok half-installed\n\n")
	}
	code, reason := check(t.Context(), dpkgRoot(t, b.String()), noneActive)
	want(t, code, reason, 1, "dpkg left packages unfinished: p1 (half-installed), p2 (half-installed), p3 (half-installed) and 2 more")
}

func TestFineStatesPass(t *testing.T) {
	code, reason := check(t.Context(), dpkgRoot(t, fine), noneActive)
	want(t, code, reason, 0, "")
}

func TestReinstreqFails(t *testing.T) {
	code, reason := check(t.Context(), dpkgRoot(t, "Package: z\nStatus: install reinstreq installed\n"), noneActive)
	want(t, code, reason, 1, "dpkg left packages unfinished: z (reinstreq)")
}

func TestMissingStatusFails(t *testing.T) {
	root := dpkgRoot(t, fine)
	os.Remove(filepath.Join(root, "var/lib/dpkg/status"))
	code, _ := check(t.Context(), root, noneActive)
	if code != 1 {
		t.Fatalf("code %d", code)
	}
}

func TestAptStartingDuringCheckDefers(t *testing.T) {
	root := dpkgRoot(t, "Package: e\nStatus: install ok half-configured\n")
	calls := 0
	active := func(context.Context, []string) ([]string, error) {
		calls++
		if calls == 1 {
			return nil, nil
		}
		return []string{"apt-daily-upgrade.service"}, nil
	}
	code, reason := check(t.Context(), root, active)
	want(t, code, reason, 75, "apt-daily-upgrade.service is running")
}
