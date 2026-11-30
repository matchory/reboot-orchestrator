package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunDefersAndReportsReason(t *testing.T) {
	l := &fakeLister{sessions: []session{{User: "alice", TTY: "pts/0", Class: "user", State: "active"}}}
	var stderr bytes.Buffer
	var w walls
	got := run(func(string) string { return "" }, t.TempDir(), l, w.wall, &stderr)
	if got != 75 || !strings.Contains(stderr.String(), "logged in: alice") {
		t.Errorf("code = %d, stderr %q", got, stderr.String())
	}
}

func TestRunNoSessionsPasses(t *testing.T) {
	var stderr bytes.Buffer
	var w walls
	if got := run(func(string) string { return "" }, t.TempDir(), &fakeLister{}, w.wall, &stderr); got != 0 {
		t.Errorf("code = %d, stderr %q", got, stderr.String())
	}
}

func TestRunDryRunDoesNotWall(t *testing.T) {
	l := &fakeLister{sessions: []session{{User: "alice", TTY: "pts/0", Class: "user", State: "active"}}}
	getenv := func(k string) string {
		if k == "REBOOT_ORCHESTRATOR_DRY_RUN" {
			return "1"
		}
		return ""
	}
	var stderr bytes.Buffer
	var w walls
	if got := run(getenv, t.TempDir(), l, w.wall, &stderr); got != 75 {
		t.Errorf("code = %d, stderr %q", got, stderr.String())
	}
	if len(w.msgs) != 0 {
		t.Errorf("wall called in a dry run: %v", w.msgs)
	}
}
