package examples

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/unitfile"
)

func needTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"curl", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
}

type result struct {
	code   int
	reason string
}

func runScript(t *testing.T, script, mode, state string, env ...string) result {
	t.Helper()
	reasonFile := filepath.Join(t.TempDir(), "reason")
	cmd := exec.Command("sh", script, mode)
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"STATE_DIRECTORY=" + state,
		"REBOOT_ORCHESTRATOR_REASON_FILE=" + reasonFile,
	}, env...)
	out, err := cmd.CombinedOutput()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run %s: %v", script, err)
	}
	reason, _ := os.ReadFile(reasonFile)
	t.Logf("%s %s: exit %d\n%s", script, mode, code, out)
	return result{code, strings.TrimSpace(string(reason))}
}

func TestExampleHooksParse(t *testing.T) {
	for name, timeout := range map[string]time.Duration{
		"swarm-auto-drain.hook": 0,
		"elasticsearch.hook":    30 * time.Minute,
	} {
		f, err := unitfile.Load(name, []string{"."}, os.DirFS("."))
		if err != nil {
			t.Fatal(err)
		}
		h, err := hook.Parse(f, nil)
		if err != nil {
			t.Fatal(err)
		}
		script := "/usr/local/libexec/" + strings.TrimSuffix(name, ".hook") + ".sh"
		if h.Phase != hook.Drain ||
			strings.Join(h.ExecStart, " ") != script+" drain" ||
			strings.Join(h.ExecRestore, " ") != script+" restore" ||
			h.Timeout != timeout {
			t.Errorf("%s parsed as %+v", name, h)
		}
	}
}

func TestSwarmDrainStatusMapping(t *testing.T) {
	needTools(t)
	for status, want := range map[int]int{200: 0, 409: 75, 503: 75, 408: 1, 403: 1, 500: 1} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/acquire" {
					t.Errorf("got %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(status)
			}))
			defer srv.Close()
			res := runScript(t, "swarm-auto-drain.sh", "drain", t.TempDir(), "SWARM_AUTO_DRAIN_URL="+srv.URL)
			if res.code != want {
				t.Errorf("exit %d, want %d", res.code, want)
			}
			if want != 0 && res.reason == "" {
				t.Error("no reason written")
			}
		})
	}
}

func TestSwarmRestore(t *testing.T) {
	needTools(t)
	for _, body := range []string{`{"released":true}`, `{"released":false}`} {
		var got string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r.Method + " " + r.URL.Path
			fmt.Fprint(w, body)
		}))
		res := runScript(t, "swarm-auto-drain.sh", "restore", t.TempDir(), "SWARM_AUTO_DRAIN_URL="+srv.URL)
		srv.Close()
		if res.code != 0 || got != "POST /release" {
			t.Errorf("%s: exit %d after %q", body, res.code, got)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv.Close()
	if res := runScript(t, "swarm-auto-drain.sh", "restore", t.TempDir(), "SWARM_AUTO_DRAIN_URL="+srv.URL); res.code != 1 {
		t.Errorf("500 on release: exit %d, want 1", res.code)
	}
}

func TestSwarmURLWithCredentialsReachesCurl(t *testing.T) {
	needTools(t)
	var user, pass, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ = r.BasicAuth()
		path = r.URL.Path
	}))
	defer srv.Close()
	const pw = `p"a\ss`
	url := strings.Replace(srv.URL, "http://", "http://user:"+pw+"@", 1) + "/"
	res := runScript(t, "swarm-auto-drain.sh", "drain", t.TempDir(), "SWARM_AUTO_DRAIN_URL="+url)
	if res.code != 0 || user != "user" || pass != pw || path != "/acquire" {
		t.Errorf("exit %d; server saw %q:%q at %q", res.code, user, pass, path)
	}
}

func TestSwarmURLWithControlCharacterRejected(t *testing.T) {
	needTools(t)
	res := runScript(t, "swarm-auto-drain.sh", "drain", t.TempDir(), "SWARM_AUTO_DRAIN_URL=http://u:secret@127.0.0.1:1/\nproxy = \"x\"")
	if res.code != 1 || !strings.Contains(res.reason, "control character") || strings.Contains(res.reason, "secret") || strings.Contains(res.reason, "proxy") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
}

// fakeES answers the calls elasticsearch.sh makes and records the others.
type fakeES struct {
	health, indices, nodes, allocation, transient string
	waited                                        string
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
	needTools(t)
	f := newFakeES()
	srv := f.serve(t)
	url := strings.Replace(srv.URL, "http://", "http://user:secret@", 1)
	state := t.TempDir()
	res := runScript(t, "elasticsearch.sh", "drain", state, esEnv(url)...)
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
	needTools(t)
	f := newFakeES()
	f.health = `{"status":"yellow","relocating_shards":0,"initializing_shards":0}`
	res := runScript(t, "elasticsearch.sh", "drain", t.TempDir(), esEnv(f.serve(t).URL)...)
	if res.code != 75 || !strings.Contains(res.reason, "yellow") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
	if len(f.calls) != 0 {
		t.Errorf("changed state: %q", f.calls)
	}
}

func TestESDrainUnreplicatedDefers(t *testing.T) {
	needTools(t)
	f := newFakeES()
	f.indices = `[{"index":"a","rep":"1"},{"index":"logs","rep":"0"}]`
	srv := f.serve(t)
	res := runScript(t, "elasticsearch.sh", "drain", t.TempDir(), esEnv(srv.URL)...)
	if res.code != 75 || !strings.Contains(res.reason, "logs") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
	if len(f.calls) != 0 {
		t.Errorf("changed state: %q", f.calls)
	}
	res = runScript(t, "elasticsearch.sh", "drain", t.TempDir(), esEnv(srv.URL, "REQUIRE_REPLICAS=0")...)
	if res.code != 0 {
		t.Errorf("REQUIRE_REPLICAS=0: exit %d: %s", res.code, res.reason)
	}
}

func TestESRestoreResetsAllocation(t *testing.T) {
	needTools(t)
	f := newFakeES()
	state := t.TempDir()
	setMarker(t, state)
	res := runScript(t, "elasticsearch.sh", "restore", state, esEnv(f.serve(t).URL)...)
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
	needTools(t)
	f := newFakeES()
	f.waited = `{"status":"red","timed_out":true}`
	state := t.TempDir()
	setMarker(t, state)
	if res := runScript(t, "elasticsearch.sh", "restore", state, esEnv(f.serve(t).URL)...); res.code != 1 {
		t.Errorf("exit %d, want 1", res.code)
	}
	if !hasMarker(state) {
		t.Error("marker removed before the restore succeeded")
	}
}

func TestESRestoreWithoutMarkerChangesNothing(t *testing.T) {
	needTools(t)
	f := newFakeES()
	res := runScript(t, "elasticsearch.sh", "restore", t.TempDir(), esEnv(f.serve(t).URL)...)
	if res.code != 0 || len(f.calls) != 0 {
		t.Errorf("exit %d, calls %q", res.code, f.calls)
	}
}

func TestESOperatorRestrictionIsLeftAlone(t *testing.T) {
	needTools(t)
	f := newFakeES()
	f.allocation = `{"cluster.routing.allocation.enable":"none"}`
	srv := f.serve(t)
	state := t.TempDir()

	if res := runScript(t, "elasticsearch.sh", "drain", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("drain exit %d: %s", res.code, res.reason)
	}
	if hasMarker(state) || len(puts(f.calls)) != 0 {
		t.Errorf("drain touched the restriction: marker %v, calls %q", hasMarker(state), f.calls)
	}
	if len(f.calls) != 1 || f.calls[0] != `POST /_flush ` {
		t.Errorf("calls %q, want only the flush", f.calls)
	}
	f.calls = nil
	if res := runScript(t, "elasticsearch.sh", "restore", state, esEnv(srv.URL)...); res.code != 0 || len(f.calls) != 0 {
		t.Errorf("restore exit %d, calls %q", res.code, f.calls)
	}
}

func TestESStaleMarkerWithUnsetAllocation(t *testing.T) {
	needTools(t)
	f := newFakeES()
	srv := f.serve(t)
	state := t.TempDir()
	setMarker(t, state)
	if res := runScript(t, "elasticsearch.sh", "drain", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("drain exit %d: %s", res.code, res.reason)
	}
	if got := puts(f.calls); len(got) != 1 || got[0] != putPrimaries {
		t.Errorf("drain puts %q", got)
	}
	f.calls = nil
	if res := runScript(t, "elasticsearch.sh", "restore", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("restore exit %d: %s", res.code, res.reason)
	}
	if got := puts(f.calls); len(got) != 1 || got[0] != putNull {
		t.Errorf("restore puts %q", got)
	}
}

func TestESFailedDrainOwnsItsRestriction(t *testing.T) {
	needTools(t)
	f := newFakeES()
	f.flushStatus = 500
	srv := f.serve(t)
	state := t.TempDir()
	if res := runScript(t, "elasticsearch.sh", "drain", state, esEnv(srv.URL)...); res.code != 1 {
		t.Fatalf("drain exit %d, want 1", res.code)
	}
	if !hasMarker(state) {
		t.Fatal("no marker after a drain that set allocation")
	}
	// The next drain finds our own primaries setting.
	f.allocation = `{"cluster.routing.allocation.enable":"primaries"}`
	f.flushStatus = 0
	f.calls = nil
	if res := runScript(t, "elasticsearch.sh", "drain", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("second drain exit %d: %s", res.code, res.reason)
	}
	if !hasMarker(state) {
		t.Error("marker lost")
	}
	f.calls = nil
	if res := runScript(t, "elasticsearch.sh", "restore", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("restore exit %d: %s", res.code, res.reason)
	}
	if got := puts(f.calls); len(got) != 1 || got[0] != putNull {
		t.Errorf("restore puts %q", got)
	}
}

func TestESTransientSettingWins(t *testing.T) {
	needTools(t)
	f := newFakeES()
	f.allocation = `{"cluster.routing.allocation.enable":"none"}`
	f.transient = `{"cluster.routing.allocation.enable":"all"}`
	state := t.TempDir()
	if res := runScript(t, "elasticsearch.sh", "drain", state, esEnv(f.serve(t).URL)...); res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.reason)
	}
	if !hasMarker(state) || len(puts(f.calls)) != 1 {
		t.Errorf("marker %v, calls %q", hasMarker(state), f.calls)
	}
}

func TestESRestoreTimesOutWhenNodeNeverRejoins(t *testing.T) {
	needTools(t)
	f := newFakeES()
	f.nodes = `[{"name":"es-2"}]`
	res := runScript(t, "elasticsearch.sh", "restore", t.TempDir(),
		esEnv(f.serve(t).URL, "ES_POLL_INTERVAL=1", "ES_REJOIN_TIMEOUT=2")...)
	if res.code != 1 || !strings.Contains(res.reason, "rejoined") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
}

func TestESURLNeedsScheme(t *testing.T) {
	needTools(t)
	res := runScript(t, "elasticsearch.sh", "drain", t.TempDir(), esEnv("user:secret@127.0.0.1:9200")...)
	if res.code != 1 || !strings.Contains(res.reason, "scheme") || strings.Contains(res.reason, "secret") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
}

func TestESDrainNeverPrintsCredentials(t *testing.T) {
	needTools(t)
	res := runScript(t, "elasticsearch.sh", "drain", t.TempDir(), esEnv("http://user:secret@127.0.0.1:1/path")...)
	if res.code != 1 || res.reason == "" || strings.Contains(res.reason, "secret") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
}

func TestESPasswordWithQuoteAndBackslash(t *testing.T) {
	needTools(t)
	var user, pass string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ = r.BasicAuth()
		fmt.Fprint(w, `{"status":"yellow"}`)
	}))
	defer srv.Close()
	const pw = `p"a\ss`
	url := strings.Replace(srv.URL, "http://", "http://user:"+pw+"@", 1)
	runScript(t, "elasticsearch.sh", "drain", t.TempDir(), esEnv(url)...)
	if user != "user" || pass != pw {
		t.Errorf("server saw %q:%q", user, pass)
	}
}

func TestESURLWithControlCharacterRejected(t *testing.T) {
	needTools(t)
	res := runScript(t, "elasticsearch.sh", "drain", t.TempDir(), esEnv("http://u:secret@127.0.0.1:1/\nproxy = \"x\"")...)
	if res.code != 1 || res.reason == "" || strings.Contains(res.reason, "secret") || strings.Contains(res.reason, "proxy") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
}

func TestESBadPollSettingRejected(t *testing.T) {
	needTools(t)
	for _, env := range []string{"ES_POLL_INTERVAL=0", "ES_POLL_INTERVAL=x", "ES_REJOIN_TIMEOUT=-5"} {
		res := runScript(t, "elasticsearch.sh", "restore", t.TempDir(), esEnv("http://127.0.0.1:1", env)...)
		if res.code != 1 || !strings.Contains(res.reason, strings.Split(env, "=")[0]) {
			t.Errorf("%s: exit %d, reason %q", env, res.code, res.reason)
		}
	}
}
