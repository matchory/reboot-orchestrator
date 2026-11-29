package host

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/matchory/reboot-orchestrator/internal/paths"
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

func TestCurrentBootID(t *testing.T) {
	root := t.TempDir()
	p := paths.Paths{Root: root}
	if _, err := CurrentBootID(p); err == nil {
		t.Error("missing file: want error")
	}
	file := filepath.Join(root, "proc/sys/kernel/random/boot_id")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("  \n"), 0o644); err != nil {
		t.Fatal(err)
	}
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
