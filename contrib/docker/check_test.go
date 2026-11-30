package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const label = "reboot-orchestrator.block=true"

// shortRoot avoids t.TempDir, whose path can exceed the Unix socket limit.
func shortRoot(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("", "dk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	return root
}

func installDockerd(t *testing.T, root, rel string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o755); err != nil {
		t.Fatal(err)
	}
}

// serve starts a fake Engine API on root's socket path.
func serve(t *testing.T, root string, h http.HandlerFunc) {
	t.Helper()
	sock := filepath.Join(root, "run/docker.sock")
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
}

func TestNoDockerdPasses(t *testing.T) {
	root := shortRoot(t)
	var called atomic.Bool
	serve(t, root, func(http.ResponseWriter, *http.Request) { called.Store(true) })
	if code, reason := check(t.Context(), root, label, time.Second); code != 0 || reason != "" {
		t.Errorf("got %d, %q", code, reason)
	}
	if called.Load() {
		t.Error("request sent without dockerd")
	}
}

func TestSbinDockerdCounts(t *testing.T) {
	root := shortRoot(t)
	installDockerd(t, root, "usr/sbin/dockerd")
	if code, _ := check(t.Context(), root, label, time.Second); code != 1 {
		t.Errorf("code = %d, want 1 (daemon unreachable)", code)
	}
}

func TestLabelledContainerBlocks(t *testing.T) {
	root := shortRoot(t)
	installDockerd(t, root, "usr/bin/dockerd")
	serve(t, root, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/json" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("filters"); got != `{"label":["reboot-orchestrator.block=true"]}` {
			t.Errorf("filters = %q", got)
		}
		w.Write([]byte(`[{"Names":["/db"]},{"Names":["/cache"]}]`))
	})
	code, reason := check(t.Context(), root, label, time.Second)
	if code != 1 || reason != "blocked by container cache, db" {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestNoMatchPasses(t *testing.T) {
	root := shortRoot(t)
	installDockerd(t, root, "usr/bin/dockerd")
	serve(t, root, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`[]`)) })
	if code, reason := check(t.Context(), root, label, time.Second); code != 0 || reason != "" {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestDaemonDownBlocks(t *testing.T) {
	root := shortRoot(t)
	installDockerd(t, root, "usr/bin/dockerd")
	code, reason := check(t.Context(), root, label, time.Second)
	if code != 1 || !strings.HasPrefix(reason, "docker: ") {
		t.Errorf("missing socket: got %d, %q", code, reason)
	}

	sock := filepath.Join(root, "run/docker.sock")
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	code, reason = check(t.Context(), root, label, time.Second)
	if code != 1 || !strings.HasPrefix(reason, "docker: ") {
		t.Errorf("dead socket: got %d, %q", code, reason)
	}
}

func TestAPIErrorBlocks(t *testing.T) {
	root := shortRoot(t)
	installDockerd(t, root, "usr/bin/dockerd")
	serve(t, root, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) })
	code, reason := check(t.Context(), root, label, time.Second)
	if code != 1 || reason != "docker: HTTP 500" {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestHungDaemonBlocks(t *testing.T) {
	root := shortRoot(t)
	installDockerd(t, root, "usr/bin/dockerd")
	serve(t, root, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	})
	code, reason := check(t.Context(), root, label, 100*time.Millisecond)
	if code != 1 || !strings.HasPrefix(reason, "docker: ") {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestMalformedBodyBlocks(t *testing.T) {
	root := shortRoot(t)
	installDockerd(t, root, "usr/bin/dockerd")
	serve(t, root, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`nope`)) })
	code, reason := check(t.Context(), root, label, time.Second)
	if code != 1 || !strings.HasPrefix(reason, "docker: ") {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestDockerdStatErrorBlocks(t *testing.T) {
	root := shortRoot(t)
	// A regular file where a directory is expected gives ENOTDIR, not ErrNotExist.
	if err := os.WriteFile(filepath.Join(root, "usr"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	code, reason := check(t.Context(), root, label, time.Second)
	if code != 1 || !strings.Contains(reason, "dockerd") {
		t.Errorf("got %d, %q", code, reason)
	}
}
