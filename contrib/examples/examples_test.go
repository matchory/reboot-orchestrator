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

// fakeES answers the calls elasticsearch.sh makes and records the others.
type fakeES struct {
	health, indices, nodes, allocation string
	waited                             string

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
		fmt.Fprintf(w, `{"persistent":%s,"transient":{}}`, f.allocation)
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

func TestESDrainGreen(t *testing.T) {
	needTools(t)
	f := newFakeES()
	srv := f.serve(t)
	url := strings.Replace(srv.URL, "http://", "http://user:secret@", 1)
	res := runScript(t, "elasticsearch.sh", "drain", t.TempDir(), esEnv(url)...)
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.reason)
	}
	want := []string{
		`PUT /_cluster/settings {"persistent":{"cluster.routing.allocation.enable":"primaries"}}`,
		`POST /_flush `,
	}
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
	res := runScript(t, "elasticsearch.sh", "restore", t.TempDir(), esEnv(f.serve(t).URL)...)
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.reason)
	}
	want := []string{
		`PUT /_cluster/settings {"persistent":{"cluster.routing.allocation.enable":null}}`,
		`GET /_cluster/health wait_for_status=yellow`,
	}
	if strings.Join(f.calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls %q, want %q", f.calls, want)
	}
}

func TestESRestoreFailsWhenClusterStaysRed(t *testing.T) {
	needTools(t)
	f := newFakeES()
	f.waited = `{"status":"red","timed_out":true}`
	if res := runScript(t, "elasticsearch.sh", "restore", t.TempDir(), esEnv(f.serve(t).URL)...); res.code != 1 {
		t.Errorf("exit %d, want 1", res.code)
	}
}

func TestESRestoreKeepsPriorRestriction(t *testing.T) {
	needTools(t)
	f := newFakeES()
	f.allocation = `{"cluster.routing.allocation.enable":"none"}`
	srv := f.serve(t)
	state := t.TempDir()

	if res := runScript(t, "elasticsearch.sh", "drain", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("drain exit %d: %s", res.code, res.reason)
	}
	if _, err := os.Stat(filepath.Join(state, "allocation-restricted")); err != nil {
		t.Fatalf("no marker: %v", err)
	}
	f.calls = nil
	if res := runScript(t, "elasticsearch.sh", "restore", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("restore exit %d: %s", res.code, res.reason)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "PUT ") {
			t.Errorf("restore changed allocation: %s", c)
		}
	}
	if _, err := os.Stat(filepath.Join(state, "allocation-restricted")); !os.IsNotExist(err) {
		t.Errorf("marker still there: %v", err)
	}
}

func TestESRestoreAfterDeferredDrain(t *testing.T) {
	needTools(t)
	f := newFakeES()
	f.allocation = `{"cluster.routing.allocation.enable":"none"}`
	f.health = `{"status":"yellow"}`
	srv := f.serve(t)
	state := t.TempDir()
	if res := runScript(t, "elasticsearch.sh", "drain", state, esEnv(srv.URL)...); res.code != 75 {
		t.Fatalf("drain exit %d", res.code)
	}
	if res := runScript(t, "elasticsearch.sh", "restore", state, esEnv(srv.URL)...); res.code != 0 {
		t.Fatalf("restore exit %d: %s", res.code, res.reason)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "PUT ") {
			t.Errorf("restore changed an operator's restriction: %s", c)
		}
	}
}

func TestESDrainNeverPrintsCredentials(t *testing.T) {
	needTools(t)
	res := runScript(t, "elasticsearch.sh", "drain", t.TempDir(), esEnv("http://user:secret@127.0.0.1:1/path")...)
	if res.code != 1 || res.reason == "" || strings.Contains(res.reason, "secret") {
		t.Errorf("exit %d, reason %q", res.code, res.reason)
	}
}
