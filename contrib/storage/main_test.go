package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRunMDRebuildButZFSDegradedFails(t *testing.T) {
	root := zfsRoot(t)
	mdArray(t, root, "md0", map[string]string{"level": "raid1", "sync_action": "recover", "degraded": "1"})
	var stderr bytes.Buffer
	getenv := func(string) string { return "" }
	if got := run(t.Context(), getenv, root, fakeZpool(t, zDegraded, 0, false), time.Second, &stderr); got != 1 || stderr.String() != "rpool: DEGRADED\n" {
		t.Fatalf("code %d, stderr %q", got, stderr.String())
	}
}

// zfsRoot is a root with the ZFS module loaded.
func zfsRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dev/zfs"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRunZFSWhenMDFine(t *testing.T) {
	var stderr bytes.Buffer
	getenv := func(string) string { return "" }
	if got := run(t.Context(), getenv, zfsRoot(t), fakeZpool(t, zDegraded, 0, false), time.Second, &stderr); got != 1 || stderr.String() != "rpool: DEGRADED\n" {
		t.Fatalf("code %d, stderr %q", got, stderr.String())
	}
}

func TestRunZpoolWithoutModulePasses(t *testing.T) {
	var stderr bytes.Buffer
	getenv := func(string) string { return "" }
	if got := run(t.Context(), getenv, t.TempDir(), fakeZpool(t, "The ZFS modules are not loaded.\n", 1, false), time.Second, &stderr); got != 0 {
		t.Fatalf("code %d, stderr %q", got, stderr.String())
	}
}

func TestRunMDRebuildWhenZFSFine(t *testing.T) {
	root := zfsRoot(t)
	mdArray(t, root, "md0", map[string]string{"level": "raid1", "sync_action": "recover", "degraded": "1"})
	var stderr bytes.Buffer
	getenv := func(string) string { return "" }
	if got := run(t.Context(), getenv, root, fakeZpool(t, zOnline, 0, false), time.Second, &stderr); got != 75 || stderr.String() != "md0: recover\n" {
		t.Fatalf("code %d, stderr %q", got, stderr.String())
	}
}
