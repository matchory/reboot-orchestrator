package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRunWritesReason(t *testing.T) {
	reasonFile := filepath.Join(t.TempDir(), "reason")
	getenv := func(k string) string {
		if k == "REBOOT_ORCHESTRATOR_REASON_FILE" {
			return reasonFile
		}
		return ""
	}
	busy := func(context.Context, []string) ([]string, error) { return []string{"apt-daily-upgrade.service"}, nil }
	var stderr bytes.Buffer
	if got := run(t.Context(), getenv, dpkgRoot(t, fine), busy, &stderr); got != 75 {
		t.Fatalf("code = %d", got)
	}
	if b, _ := os.ReadFile(reasonFile); string(b) != "apt-daily-upgrade.service is running\n" {
		t.Fatalf("reason file %q", b)
	}
}
