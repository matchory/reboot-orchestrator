package examples

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
