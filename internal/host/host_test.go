package host

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/testutil"
)

func TestLockRun(t *testing.T) {
	p := paths.Paths{Root: t.TempDir()}
	unlock, err := LockRun(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LockRun(p); !errors.Is(err, ErrLocked) {
		t.Fatalf("second lock: %v", err)
	}
	unlock()
	unlock2, err := LockRun(p)
	if err != nil {
		t.Fatalf("after unlock: %v", err)
	}
	unlock2()
}

func TestLockRunShared(t *testing.T) {
	p := paths.Paths{Root: t.TempDir()}
	unlockEx, err := LockRun(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LockRunShared(p); !errors.Is(err, ErrLocked) {
		t.Fatalf("shared under exclusive: %v", err)
	}
	unlockEx()

	unlockSh, err := LockRunShared(p)
	if err != nil {
		t.Fatal(err)
	}
	unlockSh2, err := LockRunShared(p)
	if err != nil {
		t.Fatalf("shared beside shared: %v", err)
	}
	if _, err := LockRun(p); !errors.Is(err, ErrLocked) {
		t.Fatalf("exclusive under shared: %v", err)
	}
	unlockSh()
	if _, err := LockRun(p); !errors.Is(err, ErrLocked) {
		t.Fatalf("exclusive under the other shared: %v", err)
	}
	unlockSh2()
	unlock, err := LockRun(p)
	if err != nil {
		t.Fatalf("after unlock: %v", err)
	}
	unlock()
}

func TestCurrentBootID(t *testing.T) {
	root := t.TempDir()
	p := paths.Paths{Root: root}
	if _, err := CurrentBootID(p); err == nil {
		t.Error("missing file: want error")
	}
	file := filepath.Join(root, "proc/sys/kernel/random/boot_id")
	testutil.WriteFile(t, file, "  \n")
	if _, err := CurrentBootID(p); err == nil {
		t.Error("empty file: want error")
	}
	if err := os.WriteFile(file, []byte("abc-123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if id, err := CurrentBootID(p); err != nil || id != "abc-123" {
		t.Errorf("got %q, %v", id, err)
	}
}
