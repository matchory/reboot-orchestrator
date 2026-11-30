package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeLister struct {
	sessions []session
	err      error
	called   bool
}

func (f *fakeLister) Sessions(context.Context) ([]session, error) {
	f.called = true
	return f.sessions, f.err
}

type walls struct {
	msgs []string
	err  error
}

func (w *walls) wall(msg string) error {
	w.msgs = append(w.msgs, msg)
	return w.err
}

func TestInteractiveSessionsDefer(t *testing.T) {
	l := &fakeLister{sessions: []session{
		{User: "bob", Remote: true, RemoteHost: "10.0.0.5", Class: "user", State: "active"},
		{User: "alice", TTY: "pts/0", Class: "user", State: "active"},
		{User: "alice", TTY: "pts/1", Class: "user", State: "active"},
	}}
	var w walls
	code, reason := check(context.Background(), t.TempDir(), l, w.wall)
	if code != 75 || reason != "logged in: alice, bob" {
		t.Errorf("got %d, %q", code, reason)
	}
	if len(w.msgs) != 1 || w.msgs[0] != wallMessage {
		t.Errorf("wall calls = %q", w.msgs)
	}
}

func TestNonInteractiveSessionsIgnored(t *testing.T) {
	l := &fakeLister{sessions: []session{
		{User: "a", TTY: "pts/0", Class: "manager", State: "active"},
		{User: "b", TTY: "pts/0", Class: "background", State: "active"},
		{User: "c", Class: "user", State: "active"},
		{User: "d", TTY: "pts/1", Class: "user", State: "closing"},
	}}
	var w walls
	if code, reason := check(context.Background(), t.TempDir(), l, w.wall); code != 0 {
		t.Errorf("got %d, %q", code, reason)
	}
	if len(w.msgs) != 0 {
		t.Errorf("wall calls = %q", w.msgs)
	}
}

func TestOverrideFilePasses(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, overrideFile)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	l := &fakeLister{sessions: []session{{User: "a", TTY: "pts/0", Class: "user", State: "active"}}}
	var w walls
	if code, reason := check(context.Background(), root, l, w.wall); code != 0 {
		t.Errorf("got %d, %q", code, reason)
	}
	if l.called || len(w.msgs) != 0 {
		t.Errorf("lister called %v, wall calls %q", l.called, w.msgs)
	}
}

func TestOverrideStatErrorBlocks(t *testing.T) {
	root := t.TempDir()
	// A regular file where a directory is expected: stat fails with ENOTDIR.
	if err := os.WriteFile(filepath.Join(root, "run"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	l := &fakeLister{}
	code, reason := check(context.Background(), root, l, (&walls{}).wall)
	if code != 1 || !strings.Contains(reason, overrideFile) || l.called {
		t.Errorf("got %d, %q, lister called %v", code, reason, l.called)
	}
}

func TestLogindErrorBlocks(t *testing.T) {
	l := &fakeLister{err: errors.New("no bus")}
	code, reason := check(context.Background(), t.TempDir(), l, (&walls{}).wall)
	if code != 1 || !strings.HasPrefix(reason, "logind: ") {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestWallFailureStillDefers(t *testing.T) {
	l := &fakeLister{sessions: []session{{User: "a", TTY: "pts/0", Class: "user", State: "online"}}}
	w := walls{err: errors.New("no wall")}
	if code, _ := check(context.Background(), t.TempDir(), l, w.wall); code != 75 {
		t.Errorf("code = %d", code)
	}
}
