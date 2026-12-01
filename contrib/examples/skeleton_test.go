package examples

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/unitfile"
)

// fakeService is the stand-in the skeletons drive. Its state is files in
// dir: drained, down, busy (drain exits 75), broken (drain exits 3); every
// call is appended to dir/calls.
const fakeService = `#!/bin/sh
d=$(dirname "$0")
echo "$1" >>"$d/calls"
case $1 in
is-drained) [ -e "$d/drained" ] ;;
is-up) [ ! -e "$d/down" ] ;;
drain)
	[ -e "$d/busy" ] && exit 75
	[ -e "$d/broken" ] && exit 3
	touch "$d/drained" ;;
undrain) rm -f "$d/drained" ;;
esac
`

type skeleton struct {
	interp, script string
}

func skeletons(t *testing.T) []skeleton {
	t.Helper()
	sk := []skeleton{{"sh", "skeleton.sh"}}
	if _, err := exec.LookPath("python3"); err == nil {
		sk = append(sk, skeleton{"python3", "skeleton.py"})
	} else {
		t.Log("python3 not installed: skipping skeleton.py")
	}
	return sk
}

type svc struct{ dir string }

func newService(t *testing.T) svc {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "service"), []byte(fakeService), 0o755); err != nil {
		t.Fatal(err)
	}
	return svc{dir}
}

func (s svc) set(t *testing.T, flag string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, flag), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (s svc) has(flag string) bool {
	_, err := os.Stat(filepath.Join(s.dir, flag))
	return err == nil
}

func (s svc) calls() string {
	b, _ := os.ReadFile(filepath.Join(s.dir, "calls"))
	return strings.Join(strings.Fields(string(b)), " ")
}

func (s svc) resetCalls() { os.Remove(filepath.Join(s.dir, "calls")) }

func runSkeleton(t *testing.T, sk skeleton, s svc, state, action string, env ...string) result {
	t.Helper()
	reasonFile := filepath.Join(t.TempDir(), "reason")
	cmd := exec.Command(sk.interp, sk.script, action)
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"STATE_DIRECTORY=" + state,
		"REBOOT_ORCHESTRATOR_REASON_FILE=" + reasonFile,
		"SKELETON_SERVICE=" + filepath.Join(s.dir, "service"),
		"SKELETON_POLL=0.05",
		"SKELETON_UP_TIMEOUT=1",
	}, env...)
	out, err := cmd.CombinedOutput()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run %s: %v", sk.script, err)
	}
	reason, _ := os.ReadFile(reasonFile)
	t.Logf("%s %s: exit %d\n%s", sk.script, action, code, out)
	return result{code, strings.TrimSpace(string(reason))}
}

func TestSkeletonDrain(t *testing.T) {
	for _, sk := range skeletons(t) {
		s := newService(t)
		if r := runSkeleton(t, sk, s, t.TempDir(), "drain"); r.code != 0 || !s.has("drained") {
			t.Errorf("%s: %+v, drained %v", sk.script, r, s.has("drained"))
		}
	}
}

func TestSkeletonDrainServiceBusyDefers(t *testing.T) {
	for _, sk := range skeletons(t) {
		s := newService(t)
		s.set(t, "busy")
		if r := runSkeleton(t, sk, s, t.TempDir(), "drain"); r.code != 75 || r.reason == "" {
			t.Errorf("%s: %+v", sk.script, r)
		}
	}
}

func TestSkeletonDrainBrokenFails(t *testing.T) {
	for _, sk := range skeletons(t) {
		s := newService(t)
		s.set(t, "broken")
		if r := runSkeleton(t, sk, s, t.TempDir(), "drain"); r.code != 1 || !strings.Contains(r.reason, "3") {
			t.Errorf("%s: %+v", sk.script, r)
		}
	}
}

func TestSkeletonAlreadyDrainedLeftDrained(t *testing.T) {
	for _, sk := range skeletons(t) {
		s := newService(t)
		s.set(t, "drained")
		state := t.TempDir()
		if r := runSkeleton(t, sk, s, state, "drain"); r.code != 0 {
			t.Fatalf("%s drain: %+v", sk.script, r)
		}
		if r := runSkeleton(t, sk, s, state, "restore", "REBOOT_ORCHESTRATOR_RESTORE=after-boot"); r.code != 0 {
			t.Fatalf("%s restore: %+v", sk.script, r)
		}
		if !s.has("drained") || strings.Contains(s.calls(), "undrain") {
			t.Errorf("%s: undrained an operator's drain: calls %s", sk.script, s.calls())
		}
		// A restore may run twice: the second leaves the operator's drain too.
		if r := runSkeleton(t, sk, s, state, "restore", "REBOOT_ORCHESTRATOR_RESTORE=after-boot"); r.code != 0 || !s.has("drained") {
			t.Errorf("%s: second restore %+v undid an operator's drain", sk.script, r)
		}
		// Once the operator undrained it, the next drain is this hook's own,
		// and so is its restore.
		os.Remove(filepath.Join(s.dir, "drained"))
		if r := runSkeleton(t, sk, s, state, "drain"); r.code != 0 || !s.has("drained") {
			t.Fatalf("%s: next drain %+v", sk.script, r)
		}
		if r := runSkeleton(t, sk, s, state, "restore", "REBOOT_ORCHESTRATOR_RESTORE=after-boot"); r.code != 0 || s.has("drained") {
			t.Errorf("%s: next restore %+v, drained %v", sk.script, r, s.has("drained"))
		}
	}
}

func TestSkeletonRestoreWaitsForService(t *testing.T) {
	for _, sk := range skeletons(t) {
		s := newService(t)
		s.set(t, "drained")
		s.set(t, "down")
		r := runSkeleton(t, sk, s, t.TempDir(), "restore", "REBOOT_ORCHESTRATOR_RESTORE=after-boot")
		if r.code != 1 || !strings.Contains(r.reason, "not up") || !s.has("drained") {
			t.Errorf("%s: %+v", sk.script, r)
		}
	}
}

func TestSkeletonRestoreIdempotent(t *testing.T) {
	for _, sk := range skeletons(t) {
		s := newService(t)
		state := t.TempDir()
		for i := 0; i < 2; i++ {
			if r := runSkeleton(t, sk, s, state, "restore", "REBOOT_ORCHESTRATOR_RESTORE=after-boot"); r.code != 0 || s.has("drained") {
				t.Errorf("%s run %d: %+v", sk.script, i, r)
			}
		}
	}
}

// After an aborted attempt the run may have stopped and restarted the
// service, so the restore waits for it there too.
func TestSkeletonRestoreWaitsInBothContexts(t *testing.T) {
	for _, sk := range skeletons(t) {
		for _, rc := range []string{"aborted", "after-boot"} {
			s := newService(t)
			s.set(t, "drained")
			if r := runSkeleton(t, sk, s, t.TempDir(), "restore", "REBOOT_ORCHESTRATOR_RESTORE="+rc); r.code != 0 || s.has("drained") {
				t.Fatalf("%s %s: %+v", sk.script, rc, r)
			}
			if !strings.HasPrefix(s.calls(), "is-up") {
				t.Errorf("%s %s: calls %s", sk.script, rc, s.calls())
			}
			s.set(t, "drained")
			s.set(t, "down")
			if r := runSkeleton(t, sk, s, t.TempDir(), "restore", "REBOOT_ORCHESTRATOR_RESTORE="+rc); r.code != 1 || !strings.Contains(r.reason, "not up") {
				t.Errorf("%s %s with the service down: %+v", sk.script, rc, r)
			}
		}
	}
}

func TestSkeletonHookParses(t *testing.T) {
	f, err := unitfile.Load("skeleton.hook", []string{"."}, os.DirFS("."))
	if err != nil {
		t.Fatal(err)
	}
	h, err := hook.Parse(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if h.Phase != hook.Drain || strings.Join(h.ExecStart, " ") != "/usr/local/libexec/skeleton drain" ||
		strings.Join(h.ExecRestore, " ") != "/usr/local/libexec/skeleton restore" {
		t.Fatalf("parsed as %+v", h)
	}
}

func TestSkeletonUnwritableReasonKeepsCode(t *testing.T) {
	for _, sk := range skeletons(t) {
		s := newService(t)
		s.set(t, "busy")
		r := runSkeleton(t, sk, s, t.TempDir(), "drain", "REBOOT_ORCHESTRATOR_REASON_FILE="+filepath.Join(t.TempDir(), "missing", "reason"))
		if r.code != 75 {
			t.Errorf("%s: %+v", sk.script, r)
		}
	}
}
