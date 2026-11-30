package main

import (
	"bytes"
	"testing"
	"time"
)

func TestRunMDBeforeZFS(t *testing.T) {
	root := t.TempDir()
	mdArray(t, root, "md0", map[string]string{"level": "raid1", "sync_action": "recover", "degraded": "1"})
	var stderr bytes.Buffer
	getenv := func(string) string { return "" }
	if got := run(t.Context(), getenv, root, fakeZpool(t, zDegraded, 0, false), time.Second, &stderr); got != 75 || stderr.String() != "md0: recover\n" {
		t.Fatalf("code %d, stderr %q", got, stderr.String())
	}
}

func TestRunZFSWhenMDFine(t *testing.T) {
	var stderr bytes.Buffer
	getenv := func(string) string { return "" }
	if got := run(t.Context(), getenv, t.TempDir(), fakeZpool(t, zDegraded, 0, false), time.Second, &stderr); got != 1 || stderr.String() != "rpool: DEGRADED\n" {
		t.Fatalf("code %d, stderr %q", got, stderr.String())
	}
}
