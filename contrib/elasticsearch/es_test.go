package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type result struct {
	code   int
	reason string
}

// runES runs the helper's mode with env (KEY=value) as its environment.
func runES(t *testing.T, mode, state string, env ...string) result {
	t.Helper()
	vars := map[string]string{"STATE_DIRECTORY": state}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		vars[k] = v
	}
	var stderr bytes.Buffer
	code := run(t.Context(), []string{mode}, func(k string) string { return vars[k] }, "fallback-host", &stderr)
	return result{code, strings.TrimSpace(stderr.String())}
}

// fakeES answers the calls the helper makes and records the others.
type fakeES struct {
	health, indices, nodes, allocation, transient string
	waited                                        string
	waitedStatus                                  int
	flushStatus                                   int

	mu    sync.Mutex
	calls []string
	users []string
}

func (f *fakeES) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, _, ok := r.BasicAuth(); ok {
		f.users = append(f.users, u)
	}
	body, _ := io.ReadAll(r.Body)
	call := r.Method + " " + r.URL.Path
	if r.Method != http.MethodGet {
		call += " " + string(body)
	}
	switch {
	case r.URL.Path == "/_cluster/health" && r.URL.Query().Get("wait_for_status") != "":
		f.calls = append(f.calls, call+" wait_for_status="+r.URL.Query().Get("wait_for_status"))
		if f.waitedStatus != 0 {
			w.WriteHeader(f.waitedStatus)
		}
		fmt.Fprint(w, f.waited)
	case r.URL.Path == "/_cluster/health":
		fmt.Fprint(w, f.health)
	case r.URL.Path == "/_cat/indices":
		fmt.Fprint(w, f.indices)
	case r.URL.Path == "/_cat/nodes":
		fmt.Fprint(w, f.nodes)
	case r.URL.Path == "/_cluster/settings" && r.Method == http.MethodGet:
		fmt.Fprintf(w, `{"persistent":%s,"transient":%s}`, f.allocation, f.transient)
	case r.URL.Path == "/_flush" && f.flushStatus != 0:
		f.calls = append(f.calls, call)
		w.WriteHeader(f.flushStatus)
	default:
		f.calls = append(f.calls, call)
		fmt.Fprint(w, `{"acknowledged":true}`)
	}
}

func newFakeES() *fakeES {
	return &fakeES{
		health:     `{"status":"green","relocating_shards":0,"initializing_shards":0}`,
		indices:    `[{"index":"a","rep":"1"},{"index":"b","rep":"2"}]`,
		nodes:      `[{"name":"es-1"},{"name":"es-2"}]`,
		allocation: `{}`,
		transient:  `{}`,
		waited:     `{"status":"yellow","timed_out":false}`,
	}
}

func (f *fakeES) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)
	return srv
}

func esEnv(url string, extra ...string) []string {
	return append([]string{"ES_URL=" + url, "ES_NODE_NAME=es-1"}, extra...)
}

const markerName = "allocation-set-by-drain"

func hasMarker(state string) bool {
	_, err := os.Stat(filepath.Join(state, markerName))
	return err == nil
}

func setMarker(t *testing.T, state string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(state, markerName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func puts(calls []string) []string {
	var out []string
	for _, c := range calls {
		if strings.HasPrefix(c, "PUT ") {
			out = append(out, c)
		}
	}
	return out
}

const putPrimaries = `PUT /_cluster/settings {"persistent":{"cluster.routing.allocation.enable":"primaries"}}`
const putNull = `PUT /_cluster/settings {"persistent":{"cluster.routing.allocation.enable":null}}`

func TestESDrainGreen(t *testing.T) {
	f := newFakeES()
	srv := f.serve(t)
	url := strings.Replace(srv.URL, "http://", "http://user:secret@", 1)
	state := t.TempDir()
	res := runES(t, "drain", state, esEnv(url)...)
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.reason)
	}
	if !hasMarker(state) {
		t.Error("no marker")
	}
	want := []string{putPrimaries, `POST /_flush `}
	if strings.Join(f.calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls %q, want %q", f.calls, want)
	}
	if len(f.users) == 0 || f.users[0] != "user" {
		t.Errorf("userinfo not sent as credentials: %v", f.users)
	}
}

func TestESDrainNotGreenDefers(t *testing.T) {
	f := newFakeES()
	f.health = `{"status":"yellow","relocating_shards":0,"initializing_shards":0}`
	res := runES(t, "drain", t.TempDir(), esEnv(f.serve(t).URL)...)
	if res.code != 75 || !strings.Contains(res.reason, "yellow") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
	if len(f.calls) != 0 {
		t.Errorf("changed state: %q", f.calls)
	}
}

func TestESDrainUnreplicatedDefers(t *testing.T) {
	f := newFakeES()
	f.indices = `[{"index":"a","rep":"1"},{"index":"logs","rep":"0"}]`
	srv := f.serve(t)
	res := runES(t, "drain", t.TempDir(), esEnv(srv.URL)...)
	if res.code != 75 || !strings.Contains(res.reason, "logs") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
	if len(f.calls) != 0 {
		t.Errorf("changed state: %q", f.calls)
	}
	res = runES(t, "drain", t.TempDir(), esEnv(srv.URL, "REQUIRE_REPLICAS=0")...)
	if res.code != 0 {
		t.Errorf("REQUIRE_REPLICAS=0: exit %d: %s", res.code, res.reason)
	}
}

func TestESRestoreResetsAllocation(t *testing.T) {
	f := newFakeES()
	state := t.TempDir()
	setMarker(t, state)
	res := runES(t, "restore", state, esEnv(f.serve(t).URL)...)
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.reason)
	}
	want := []string{putNull, `GET /_cluster/health wait_for_status=yellow`}
	if strings.Join(f.calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls %q, want %q", f.calls, want)
	}
	if hasMarker(state) {
		t.Error("marker still there")
	}
}

func TestESRestoreFailsWhenClusterStaysRed(t *testing.T) {
	f := newFakeES()
	f.waited = `{"status":"red","timed_out":true}`
	state := t.TempDir()
	setMarker(t, state)
	if res := runES(t, "restore", state, esEnv(f.serve(t).URL)...); res.code != 1 {
		t.Errorf("exit %d, want 1", res.code)
	}
	if !hasMarker(state) {
		t.Error("marker removed before the restore succeeded")
	}
}

func TestESRestoreWithoutMarkerChangesNothing(t *testing.T) {
	f := newFakeES()
	res := runES(t, "restore", t.TempDir(), esEnv(f.serve(t).URL)...)
	if res.code != 0 || len(f.calls) != 0 {
		t.Errorf("exit %d, calls %q", res.code, f.calls)
	}
}

func TestESOperatorRestrictionIsLeftAlone(t *testing.T) {
	f := newFakeES()
	f.allocation = `{"cluster.routing.allocation.enable":"none"}`
	srv := f.serve(t)
	state := t.TempDir()

	if res := runES(t, "drain", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("drain exit %d: %s", res.code, res.reason)
	}
	if hasMarker(state) || len(puts(f.calls)) != 0 {
		t.Errorf("drain touched the restriction: marker %v, calls %q", hasMarker(state), f.calls)
	}
	if len(f.calls) != 1 || f.calls[0] != `POST /_flush ` {
		t.Errorf("calls %q, want only the flush", f.calls)
	}
	f.calls = nil
	if res := runES(t, "restore", state, esEnv(srv.URL)...); res.code != 0 || len(f.calls) != 0 {
		t.Errorf("restore exit %d, calls %q", res.code, f.calls)
	}
}

func TestESStaleMarkerWithUnsetAllocation(t *testing.T) {
	f := newFakeES()
	srv := f.serve(t)
	state := t.TempDir()
	setMarker(t, state)
	if res := runES(t, "drain", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("drain exit %d: %s", res.code, res.reason)
	}
	if got := puts(f.calls); len(got) != 1 || got[0] != putPrimaries {
		t.Errorf("drain puts %q", got)
	}
	f.calls = nil
	if res := runES(t, "restore", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("restore exit %d: %s", res.code, res.reason)
	}
	if got := puts(f.calls); len(got) != 1 || got[0] != putNull {
		t.Errorf("restore puts %q", got)
	}
}

func TestESFailedDrainOwnsItsRestriction(t *testing.T) {
	f := newFakeES()
	f.flushStatus = 500
	srv := f.serve(t)
	state := t.TempDir()
	if res := runES(t, "drain", state, esEnv(srv.URL)...); res.code != 1 {
		t.Fatalf("drain exit %d, want 1", res.code)
	}
	if !hasMarker(state) {
		t.Fatal("no marker after a drain that set allocation")
	}
	// The next drain finds our own primaries setting.
	f.allocation = `{"cluster.routing.allocation.enable":"primaries"}`
	f.flushStatus = 0
	f.calls = nil
	if res := runES(t, "drain", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("second drain exit %d: %s", res.code, res.reason)
	}
	if !hasMarker(state) {
		t.Error("marker lost")
	}
	f.calls = nil
	if res := runES(t, "restore", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("restore exit %d: %s", res.code, res.reason)
	}
	if got := puts(f.calls); len(got) != 1 || got[0] != putNull {
		t.Errorf("restore puts %q", got)
	}
}

func TestESTransientAllBlocks(t *testing.T) {
	f := newFakeES()
	f.allocation = `{"cluster.routing.allocation.enable":"none"}`
	f.transient = `{"cluster.routing.allocation.enable":"all"}`
	state := t.TempDir()
	res := runES(t, "drain", state, esEnv(f.serve(t).URL)...)
	if res.code != 1 || !strings.Contains(res.reason, "transient") {
		t.Fatalf("exit %d: %s", res.code, res.reason)
	}
	if hasMarker(state) || len(puts(f.calls)) != 0 {
		t.Errorf("marker %v, calls %q", hasMarker(state), f.calls)
	}
}

func TestESTransientRestrictionIsLeftAlone(t *testing.T) {
	f := newFakeES()
	f.transient = `{"cluster.routing.allocation.enable":"none"}`
	state := t.TempDir()
	if res := runES(t, "drain", state, esEnv(f.serve(t).URL)...); res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.reason)
	}
	if hasMarker(state) || len(puts(f.calls)) != 0 {
		t.Errorf("marker %v, calls %q", hasMarker(state), f.calls)
	}
}

func TestESRestoreYellowTimeoutIs408(t *testing.T) {
	f := newFakeES()
	f.waited, f.waitedStatus = `{"status":"red","timed_out":true}`, 408
	state := t.TempDir()
	setMarker(t, state)
	res := runES(t, "restore", state, esEnv(f.serve(t).URL)...)
	if res.code != 1 || res.reason != "cluster did not reach yellow within 5 minutes" {
		t.Fatalf("exit %d: %q", res.code, res.reason)
	}
}

func TestESRestoreTimesOutWhenNodeNeverRejoins(t *testing.T) {
	f := newFakeES()
	f.nodes = `[{"name":"es-2"}]`
	res := runES(t, "restore", t.TempDir(),
		esEnv(f.serve(t).URL, "ES_POLL_INTERVAL=10ms", "ES_REJOIN_TIMEOUT=50ms")...)
	if res.code != 1 || !strings.Contains(res.reason, "rejoined") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
}

func TestESURLNeedsScheme(t *testing.T) {
	res := runES(t, "drain", t.TempDir(), esEnv("user:secret@127.0.0.1:9200")...)
	if res.code != 1 || !strings.Contains(res.reason, "http or https") || strings.Contains(res.reason, "secret") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
}

func TestESDrainNeverPrintsCredentials(t *testing.T) {
	res := runES(t, "drain", t.TempDir(), esEnv("http://user:secret@127.0.0.1:1/path")...)
	if res.code != 1 || res.reason == "" || strings.Contains(res.reason, "secret") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
}

func TestESPasswordWithQuoteAndBackslash(t *testing.T) {
	var user, pass string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ = r.BasicAuth()
		fmt.Fprint(w, `{"status":"yellow"}`)
	}))
	defer srv.Close()
	url := strings.Replace(srv.URL, "http://", "http://user:p%22a%5Css@", 1)
	runES(t, "drain", t.TempDir(), esEnv(url)...)
	if user != "user" || pass != `p"a\ss` {
		t.Errorf("server saw %q:%q", user, pass)
	}
}

func TestESURLWithControlCharacterRejected(t *testing.T) {
	res := runES(t, "drain", t.TempDir(), esEnv("http://u:secret@127.0.0.1:1/\nproxy = \"x\"")...)
	if res.code != 1 || res.reason == "" || strings.Contains(res.reason, "secret") || strings.Contains(res.reason, "proxy") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
}

func TestESBadPollSettingRejected(t *testing.T) {
	for _, env := range []string{"ES_POLL_INTERVAL=0", "ES_POLL_INTERVAL=x", "ES_REJOIN_TIMEOUT=-5"} {
		res := runES(t, "restore", t.TempDir(), esEnv("http://127.0.0.1:1", env)...)
		if res.code != 1 || !strings.Contains(res.reason, strings.Split(env, "=")[0]) {
			t.Errorf("%s: exit %d, reason %q", env, res.code, res.reason)
		}
	}
}

func TestESPollSettingsAcceptBareSeconds(t *testing.T) {
	s, err := loadSettings(func(k string) string {
		return map[string]string{"ES_URL": "http://es:9200", "ES_POLL_INTERVAL": "5", "ES_REJOIN_TIMEOUT": "300"}[k]
	}, "h")
	if err != nil || s.Poll != 5*time.Second || s.RejoinTimeout != 300*time.Second {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestESNodeNameDefaultsToHost(t *testing.T) {
	s, err := loadSettings(func(k string) string { return map[string]string{"ES_URL": "http://es:9200"}[k] }, "es-7")
	if err != nil || s.Node != "es-7" {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestESNodeNameRequiredWithoutHost(t *testing.T) {
	if _, err := loadSettings(func(k string) string { return map[string]string{"ES_URL": "http://es:9200"}[k] }, ""); err == nil {
		t.Fatal("empty node name accepted")
	}
}

func TestESRestoreFailsAtOnceOn4xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	res := runES(t, "restore", t.TempDir(), esEnv(srv.URL, "ES_POLL_INTERVAL=10ms", "ES_REJOIN_TIMEOUT=1h")...)
	if res.code != 1 || !strings.Contains(res.reason, "HTTP 401") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
}

func TestESRestoreKeepsWaitingOn5xx(t *testing.T) {
	var n int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if n++; n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `[{"name":"es-1"}]`)
	}))
	defer srv.Close()
	res := runES(t, "restore", t.TempDir(), esEnv(srv.URL, "ES_POLL_INTERVAL=10ms", "ES_REJOIN_TIMEOUT=5s")...)
	if res.code != 0 {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
}
