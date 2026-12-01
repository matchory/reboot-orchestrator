package main

import (
	"os"
	"path/filepath"
	"testing"
)

func mdArray(t *testing.T, root, name string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(root, "sys/block", name, "md")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for f, v := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func want(t *testing.T, code int, reason string, wantCode int, wantReason string) {
	t.Helper()
	if code != wantCode || reason != wantReason {
		t.Fatalf("got %d %q, want %d %q", code, reason, wantCode, wantReason)
	}
}

func TestMDIdlePasses(t *testing.T) {
	root := t.TempDir()
	mdArray(t, root, "md0", map[string]string{"level": "raid1", "sync_action": "idle", "degraded": "0"})
	code, reason := checkMD(root)
	want(t, code, reason, 0, "")
}

func TestMDRebuildDefers(t *testing.T) {
	for _, action := range []string{"resync", "recover", "reshape"} {
		root := t.TempDir()
		mdArray(t, root, "md0", map[string]string{"level": "raid1", "sync_action": action, "degraded": "0"})
		code, reason := checkMD(root)
		want(t, code, reason, 75, "md0: "+action)
	}
}

func TestMDCheckAndRepairPass(t *testing.T) {
	for _, action := range []string{"check", "repair"} {
		root := t.TempDir()
		mdArray(t, root, "md0", map[string]string{"level": "raid1", "sync_action": action, "degraded": "0"})
		code, reason := checkMD(root)
		want(t, code, reason, 0, "")
	}
}

func TestMDDegradedFails(t *testing.T) {
	root := t.TempDir()
	mdArray(t, root, "md0", map[string]string{"level": "raid1", "sync_action": "idle", "degraded": "0"})
	mdArray(t, root, "md1", map[string]string{"level": "raid1", "sync_action": "idle", "degraded": "1"})
	code, reason := checkMD(root)
	want(t, code, reason, 1, "md1: degraded")
}

func TestMDDegradedRecoveringDefers(t *testing.T) {
	root := t.TempDir()
	mdArray(t, root, "md1", map[string]string{"level": "raid1", "sync_action": "recover", "degraded": "1"})
	code, reason := checkMD(root)
	want(t, code, reason, 75, "md1: recover")
}

func TestMDNoRedundancyPasses(t *testing.T) {
	root := t.TempDir()
	mdArray(t, root, "md0", map[string]string{"level": "raid0"})
	mdArray(t, root, "md1", map[string]string{"level": "linear", "sync_action": "none"})
	code, reason := checkMD(root)
	want(t, code, reason, 0, "")
}

func TestNoMDPasses(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sys/block/sda"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, reason := checkMD(root)
	want(t, code, reason, 0, "")
}

func TestMDDegradedBeatsRebuildElsewhere(t *testing.T) {
	root := t.TempDir()
	mdArray(t, root, "md0", map[string]string{"level": "raid1", "sync_action": "idle", "degraded": "1"})
	mdArray(t, root, "md1", map[string]string{"level": "raid1", "sync_action": "resync", "degraded": "0"})
	code, reason := checkMD(root)
	want(t, code, reason, 1, "md0: degraded")
}
