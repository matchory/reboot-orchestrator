package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/clock"
	"github.com/matchory/reboot-orchestrator/internal/host"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
	"github.com/matchory/reboot-orchestrator/internal/sysd/fake"
)

const textfileDir = "/var/lib/node_exporter/textfile"

type tenv struct {
	t      *testing.T
	env    *cliEnv
	sys    *fake.Systemd
	clock  *clock.Fake
	stdout bytes.Buffer
	stderr bytes.Buffer
	vars   map[string]string
}

func newTenv(t *testing.T) *tenv {
	t.Helper()
	e := &tenv{
		t:     t,
		sys:   &fake.Systemd{TimerOn: true},
		clock: &clock.Fake{T: time.Date(2026, 1, 2, 1, 30, 0, 0, time.UTC)},
		vars:  map[string]string{},
	}
	e.env = &cliEnv{
		Paths:      paths.Paths{Root: t.TempDir()},
		Clock:      e.clock,
		NewSystemd: func(context.Context) (sysd.Systemd, error) { return e.sys, nil },
		Getenv:     func(k string) string { return e.vars[k] },
		Stdout:     &e.stdout,
		Stderr:     &e.stderr,
	}
	e.write(e.env.Paths.ConfigFile(), "[Reboot]\nMaintenanceWindow=01:00 3h\n[Metrics]\nTextfileDirectory="+textfileDir+"\n")
	if err := os.MkdirAll(e.env.Paths.Abs(textfileDir), 0o755); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *tenv) write(logical, content string) {
	e.t.Helper()
	p := e.env.Paths.Abs(logical)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *tenv) store() *state.Store {
	return &state.Store{Dir: e.env.Paths.Abs(e.env.Paths.StateDir())}
}

func (e *tenv) do(args ...string) int {
	e.stdout.Reset()
	e.stderr.Reset()
	return dispatch(context.Background(), e.env, append([]string{"reboot-orchestrator"}, args...))
}

func TestDispatchGenerator(t *testing.T) {
	e := newTenv(t)
	out := t.TempDir()
	code := dispatch(context.Background(), e.env, []string{"/usr/lib/systemd/system-generators/reboot-orchestrator-generator", out, "", ""})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	b, err := os.ReadFile(filepath.Join(out, "reboot-orchestrator.timer.d/50-maintenance-window.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "OnCalendar=*-*-* 01:00:00 UTC") {
		t.Errorf("drop-in: %q", b)
	}
}

func TestRunExitCodes(t *testing.T) {
	e := newTenv(t)
	e.write("/run/reboot-required", "")
	e.write(e.env.Paths.ConfigFile(), "[Reboot]\nMaintenanceWindow=01:00 3h\nRequireHooks=drain\n")
	if code := e.do("run"); code != 0 {
		t.Errorf("blocked: exit %d, stderr %s", code, e.stderr.String())
	}
	if !strings.Contains(e.stderr.String(), "REBOOT_ORCHESTRATOR_OUTCOME=blocked") {
		t.Errorf("summary missing: %s", e.stderr.String())
	}
	e.write(e.env.Paths.ConfigFile(), "[Reboot]\nBogus=1\n")
	if code := e.do("run"); code != 1 {
		t.Errorf("failed: exit %d, stderr %s", code, e.stderr.String())
	}
	if !strings.Contains(e.stderr.String(), "REBOOT_ORCHESTRATOR_OUTCOME=failed") {
		t.Errorf("summary missing: %s", e.stderr.String())
	}
}

func TestRunDryRun(t *testing.T) {
	e := newTenv(t)
	e.write("/run/reboot-required", "")
	if code := e.do("run", "--dry-run"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	if !strings.Contains(e.stdout.String(), "would reboot") {
		t.Errorf("stdout: %s", e.stdout.String())
	}
}

func TestRunFleetLockNeedsMachineID(t *testing.T) {
	e := newTenv(t)
	e.write(e.env.Paths.ConfigFile(), "[FleetLock]\nURL=http://127.0.0.1:1\n")
	for _, c := range []string{"run", "health-check", "release-lock"} {
		if code := e.do(c); code != 1 || !strings.Contains(e.stderr.String(), "machine-id") {
			t.Errorf("%s: exit %d, stderr %q", c, code, e.stderr.String())
		}
	}
}

func TestPauseRequiresReason(t *testing.T) {
	e := newTenv(t)
	if code := e.do("pause"); code != 2 {
		t.Errorf("exit %d", code)
	}
	if code := e.do("pause", "--reason", "  "); code != 2 {
		t.Errorf("blank reason: exit %d", code)
	}
	if code := e.do("pause", "--reason", "db migration"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	reason, since, ok, err := e.store().Paused()
	if err != nil || !ok || reason != "db migration" || since != e.clock.T.Unix() {
		t.Errorf("paused = %q %d %v %v", reason, since, ok, err)
	}
	if code := e.do("unpause"); code != 0 {
		t.Fatalf("unpause exit %d", code)
	}
	if _, _, ok, _ := e.store().Paused(); ok {
		t.Error("still paused")
	}
}

func TestStatusOutput(t *testing.T) {
	e := newTenv(t)
	st := e.store()
	if err := st.Pause("db migration", time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRequiredSince(time.Date(2026, 1, 1, 6, 0, 0, 0, time.UTC).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := st.AddDrain(state.DrainRecord{Hook: "swarm.hook", Seq: 1}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLockHeld(time.Date(2026, 1, 2, 1, 0, 0, 0, time.UTC).Unix()); err != nil {
		t.Fatal(err)
	}
	e.write(textfileDir+"/reboot-orchestrator-run.prom",
		"reboot_orchestrator_last_run_timestamp_seconds 1767315000\n"+
			`reboot_orchestrator_last_outcome{outcome="blocked",reason="a \"quoted\" reason"} 1`+"\n")
	if code := e.do("status"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	want := `timer: enabled
paused: yes (db migration, since 2026-01-01T12:00:00Z)
reboot required: yes (since 2026-01-01T06:00:00Z)
maintenance window: open until 2026-01-02T04:00:00Z
pending restores: swarm.hook
last outcome: blocked (a "quoted" reason) at 2026-01-02T00:50:00Z
fleet lock: held since 2026-01-02T01:00:00Z
`
	if got := e.stdout.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStatusLastOutcomeFromState(t *testing.T) {
	e := newTenv(t)
	// Metrics off: the state record alone carries the last outcome, and it
	// wins over a stale metrics file.
	e.write(textfileDir+"/reboot-orchestrator-run.prom",
		`reboot_orchestrator_last_outcome{outcome="paused",reason="old"} 1`+"\n")
	if err := e.store().SetLastOutcome(state.Outcome{Outcome: "rebooting", Reason: "rebooting now", At: 1767315000}); err != nil {
		t.Fatal(err)
	}
	for _, conf := range []string{
		"[Reboot]\nMaintenanceWindow=01:00 3h\n[Metrics]\nTextfileDirectory=" + textfileDir + "\n",
		"[Reboot]\nMaintenanceWindow=01:00 3h\n",
	} {
		e.write(e.env.Paths.ConfigFile(), conf)
		if code := e.do("status"); code != 0 {
			t.Fatalf("exit %d: %s", code, e.stderr.String())
		}
		if !strings.Contains(e.stdout.String(), "last outcome: rebooting (rebooting now) at 2026-01-02T00:50:00Z\n") {
			t.Errorf("got:\n%s", e.stdout.String())
		}
	}
}

func TestStatusIdle(t *testing.T) {
	e := newTenv(t)
	e.sys.TimerOn = false
	e.clock.T = time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)
	if code := e.do("status"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	want := `timer: disabled
paused: no
reboot required: no
maintenance window: next starts 2026-01-03T01:00:00Z
pending restores: none
last outcome: none recorded
fleet lock: not held
`
	if got := e.stdout.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStatusWithInvalidConfig(t *testing.T) {
	e := newTenv(t)
	e.write(e.env.Paths.ConfigFile(), "[Reboot]\nBogus=1\n")
	if err := e.store().Pause("hold", 1767225600); err != nil {
		t.Fatal(err)
	}
	if code := e.do("status"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	out := e.stdout.String()
	if !strings.Contains(out, "config: invalid: ") || !strings.Contains(out, "paused: yes (hold, since 2026-01-01T00:00:00Z)") {
		t.Errorf("got:\n%s", out)
	}
}

func TestVerifyReportsErrors(t *testing.T) {
	e := newTenv(t)
	if code := e.do("verify"); code != 0 || e.stdout.String() != "ok\n" {
		t.Errorf("clean: exit %d, out %q, err %q", code, e.stdout.String(), e.stderr.String())
	}
	e.write("/etc/reboot-orchestrator/hooks/bad.hook", "[Hook]\nPhase=nonsense\n")
	if code := e.do("verify"); code != 1 || !strings.Contains(e.stdout.String(), "bad.hook") || hasOKLine(e.stdout.String()) {
		t.Errorf("bad hook: exit %d, out %q", code, e.stdout.String())
	}
	e.write("/etc/reboot-orchestrator/hooks/bad.hook", "[Hook]\nPhase=drain\nExecStart=/bin/true\nExecRestore=/bin/true\n")
	e.write(e.env.Paths.ConfigFile(), "[Reboot]\nBogus=1\n")
	if code := e.do("verify"); code != 1 || !strings.Contains(e.stdout.String(), "Bogus") {
		t.Errorf("bad config: exit %d, out %q", code, e.stdout.String())
	}
}

func TestVerifyFiles(t *testing.T) {
	e := newTenv(t)
	dir := t.TempDir()
	goodConf := filepath.Join(dir, "10-good.conf")
	badConf := filepath.Join(dir, "20-bad.conf")
	goodHook := filepath.Join(dir, "good.hook")
	badHook := filepath.Join(dir, "bad.hook")
	for p, body := range map[string]string{
		goodConf: "[Reboot]\nMaintenanceWindow=02:00 1h\n",
		badConf:  "[Reboot]\nMaintenanceWindow=whenever\n",
		goodHook: "[Hook]\nPhase=precondition\nExecStart=/bin/true\n",
		badHook:  "[Hook]\nPhase=drain\nExecStart=/bin/true\n",
	} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if code := e.do("verify", goodConf, goodHook); code != 0 || e.stdout.String() != "ok\n" {
		t.Errorf("good: exit %d, out %q", code, e.stdout.String())
	}
	if code := e.do("verify", badConf, badHook, goodHook); code != 1 {
		t.Errorf("bad: exit %d", code)
	}
	out := e.stdout.String()
	if !strings.Contains(out, badConf) || !strings.Contains(out, badHook) || hasOKLine(out) {
		t.Errorf("out: %q", out)
	}
}

func TestCatShowsSources(t *testing.T) {
	e := newTenv(t)
	e.write("/etc/reboot-orchestrator/hooks/db.hook", "[Hook]\nPhase=precondition\nExecStart=/bin/true\n")
	e.write("/etc/reboot-orchestrator/hooks/db.hook.d/10-extra.conf", "[Hook]\nTimeoutSec=5\n")
	if code := e.do("cat", "db.hook"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	want := "# /etc/reboot-orchestrator/hooks/db.hook\n[Hook]\nPhase=precondition\nExecStart=/bin/true\n\n" +
		"# /etc/reboot-orchestrator/hooks/db.hook.d/10-extra.conf\n[Hook]\nTimeoutSec=5\n"
	if got := e.stdout.String(); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
	if code := e.do("cat", "missing.hook"); code != 1 {
		t.Errorf("missing: exit %d", code)
	}
	if code := e.do("cat"); code != 2 {
		t.Errorf("no name: exit %d", code)
	}
}

func TestDeferWhileActive(t *testing.T) {
	e := newTenv(t)
	reason := "/run/reboot-orchestrator/reason/x"
	e.write(reason, "")
	e.vars["REBOOT_ORCHESTRATOR_REASON_FILE"] = reason
	if code := e.do("defer-while-active", "backup@*.service", "dump.service"); code != 0 {
		t.Errorf("none active: exit %d", code)
	}
	e.sys.Active = []string{"backup@db.service"}
	if code := e.do("defer-while-active", "backup@*.service"); code != 75 {
		t.Errorf("active: exit %d", code)
	}
	b, _ := os.ReadFile(e.env.Paths.Abs(reason))
	if string(b) != "deferred: backup@db.service active\n" {
		t.Errorf("reason file: %q", b)
	}
	if code := e.do("defer-while-active"); code != 2 {
		t.Errorf("no globs: exit %d", code)
	}
}

func TestMetrics(t *testing.T) {
	e := newTenv(t)
	e.write("/run/reboot-required", "")
	if code := e.do("metrics"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	b, err := os.ReadFile(e.env.Paths.Abs(textfileDir + "/reboot-orchestrator-status.prom"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	now := e.clock.T.Unix()
	for _, w := range []string{
		"reboot_orchestrator_enabled 1\n",
		"reboot_orchestrator_paused 0\n",
		"reboot_orchestrator_reboot_required 1\n",
		"reboot_orchestrator_reboot_required_since_timestamp_seconds " + strconv.FormatFloat(float64(now), 'g', -1, 64) + "\n",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in\n%s", w, got)
		}
	}
	for _, c := range e.sys.CallLog() {
		if strings.HasPrefix(c, "run ") {
			t.Errorf("sentinel command ran: %s", c)
		}
	}
	e.write(e.env.Paths.ConfigFile(), "[Reboot]\nMaintenanceWindow=01:00 3h\n[RebootSentinel]\nPath=/run/none\nCommand=/bin/check\n[Metrics]\nTextfileDirectory="+textfileDir+"\n")
	e.sys.Update(func(f *fake.Systemd) { f.Calls = nil })
	if code := e.do("metrics"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	if c := e.sys.CallLog(); !slices.Contains(c, "run reboot-orchestrator-sentinel-metrics.service /bin/check") {
		t.Errorf("calls %q", c)
	}
	e.write(e.env.Paths.ConfigFile(), "[Reboot]\nMaintenanceWindow=01:00 3h\n[Metrics]\nTextfileDirectory="+textfileDir+"\n")
	if err := os.Remove(e.env.Paths.Abs("/run/reboot-required")); err != nil {
		t.Fatal(err)
	}
	e.sys.TimerOn = false
	if code := e.do("metrics"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	b, _ = os.ReadFile(e.env.Paths.Abs(textfileDir + "/reboot-orchestrator-status.prom"))
	for _, w := range []string{"reboot_orchestrator_enabled 0\n", "reboot_orchestrator_reboot_required 0\n", "reboot_orchestrator_reboot_required_since_timestamp_seconds 0\n"} {
		if !strings.Contains(string(b), w) {
			t.Errorf("missing %q in\n%s", w, b)
		}
	}
}

func TestReleaseLockWithoutURL(t *testing.T) {
	e := newTenv(t)
	if code := e.do("release-lock"); code != 1 || !strings.Contains(e.stderr.String(), "no FleetLock URL configured") {
		t.Errorf("exit %d, stderr %q", code, e.stderr.String())
	}
	if err := e.store().SetLockHeld(1); err != nil {
		t.Fatal(err)
	}
	if code := e.do("release-lock"); code != 1 || !strings.Contains(e.stderr.String(), "remains") {
		t.Errorf("exit %d, stderr %q", code, e.stderr.String())
	}
	if _, ok, _ := e.store().LockHeld(); !ok {
		t.Error("record cleared")
	}
}

func TestSystemdUnavailable(t *testing.T) {
	e := newTenv(t)
	e.env.NewSystemd = func(context.Context) (sysd.Systemd, error) { return nil, errors.New("no bus") }
	if code := e.do("run"); code != 1 || !strings.Contains(e.stderr.String(), "no bus") {
		t.Errorf("exit %d, stderr %q", code, e.stderr.String())
	}
}

func TestUnknownCommand(t *testing.T) {
	e := newTenv(t)
	if code := e.do("frobnicate"); code != 2 || !strings.Contains(e.stderr.String(), "usage") {
		t.Errorf("exit %d, stderr %q", code, e.stderr.String())
	}
	if code := e.do(); code != 2 {
		t.Errorf("no command: exit %d", code)
	}
	if code := e.do("run", "--bogus"); code != 2 {
		t.Errorf("bad flag: exit %d", code)
	}
}

func hasOKLine(out string) bool {
	for _, l := range strings.Split(out, "\n") {
		if l == "ok" {
			return true
		}
	}
	return false
}

func TestGeneratorFailureReachesStderrOnce(t *testing.T) {
	e := newTenv(t)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	code := dispatch(context.Background(), e.env, []string{"/x/reboot-orchestrator-generator", file})
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	if n := strings.Count(e.stderr.String(), "reboot-orchestrator-generator:"); n != 1 {
		t.Errorf("stderr has the error %d times: %q", n, e.stderr.String())
	}
}

func fleetServer(t *testing.T, status int) (*httptest.Server, *[]string) {
	t.Helper()
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		w.WriteHeader(status)
		if status != 200 {
			w.Write([]byte(`{"kind":"boom","value":"nope"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestReleaseLockWithServer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		code   int
		held   bool
	}{{"success", 200, 0, false}, {"server error", 500, 1, true}} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTenv(t)
			srv, hits := fleetServer(t, tc.status)
			e.write("/etc/machine-id", "0123456789abcdef0123456789abcdef\n")
			e.write(e.env.Paths.ConfigFile(), "[FleetLock]\nURL="+srv.URL+"\nGroup=g\n")
			if err := e.store().SetLockHeld(5); err != nil {
				t.Fatal(err)
			}
			if code := e.do("release-lock"); code != tc.code {
				t.Errorf("exit %d, stderr %q", code, e.stderr.String())
			}
			if len(*hits) != 1 || !strings.HasSuffix((*hits)[0], "/v1/steady-state") {
				t.Errorf("requests %q", *hits)
			}
			if _, held, _ := e.store().LockHeld(); held != tc.held {
				t.Errorf("record held=%v", held)
			}
		})
	}
}

func TestMetricsSentinelErrorStillWritesGauges(t *testing.T) {
	e := newTenv(t)
	e.write(e.env.Paths.ConfigFile(), "[Reboot]\nMaintenanceWindow=01:00 3h\n[RebootSentinel]\nPath=/run/none\nCommand=/bin/check\n[Metrics]\nTextfileDirectory="+textfileDir+"\n")
	e.sys.OnRun = func(sysd.ExecSpec) (sysd.ExecResult, error) { return sysd.ExecResult{ExitCode: 7}, nil }
	if code := e.do("metrics"); code != 1 {
		t.Errorf("exit %d", code)
	}
	b, err := os.ReadFile(e.env.Paths.Abs(textfileDir + "/reboot-orchestrator-status.prom"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if !strings.Contains(got, "reboot_orchestrator_enabled 1\n") || !strings.Contains(got, "reboot_orchestrator_paused 0\n") || strings.Contains(got, "reboot_required") {
		t.Errorf("got:\n%s", got)
	}
}

func TestStrayArgsRejected(t *testing.T) {
	e := newTenv(t)
	for _, c := range []string{"restore", "health-check", "unpause", "status", "metrics", "release-lock"} {
		if code := e.do(c, "extra"); code != 2 {
			t.Errorf("%s extra: exit %d", c, code)
		}
	}
}

func TestCatNewlineBetweenSources(t *testing.T) {
	e := newTenv(t)
	e.write("/etc/reboot-orchestrator/hooks/db.hook", "[Hook]\nPhase=precondition\nExecStart=/bin/true")
	e.write("/etc/reboot-orchestrator/hooks/db.hook.d/10-extra.conf", "[Hook]\nTimeoutSec=5")
	if code := e.do("cat", "db.hook"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	want := "# /etc/reboot-orchestrator/hooks/db.hook\n[Hook]\nPhase=precondition\nExecStart=/bin/true\n\n" +
		"# /etc/reboot-orchestrator/hooks/db.hook.d/10-extra.conf\n[Hook]\nTimeoutSec=5\n"
	if got := e.stdout.String(); got != want {
		t.Errorf("got %q", got)
	}
}

func TestJournalSummary(t *testing.T) {
	e := newTenv(t)
	e.write("/run/reboot-required", "")
	e.write(e.env.Paths.ConfigFile(), "[Reboot]\nRequireHooks=drain\n")
	var msg string
	var vars map[string]string
	e.env.JournalSend = func(m string, v map[string]string, failed bool) error { msg, vars = m, v; return nil }
	e.vars["JOURNAL_STREAM"] = "8:1234"
	if code := e.do("run"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if vars["REBOOT_ORCHESTRATOR_OUTCOME"] != "blocked" || !strings.Contains(vars["REBOOT_ORCHESTRATOR_REASON"], "RequireHooks=drain") || msg == "" {
		t.Errorf("msg %q vars %v", msg, vars)
	}
	if strings.Contains(e.stderr.String(), "REBOOT_ORCHESTRATOR_OUTCOME") {
		t.Errorf("also logged as text: %s", e.stderr.String())
	}
	delete(e.vars, "JOURNAL_STREAM")
	msg = ""
	e.do("run")
	if msg != "" || !strings.Contains(e.stderr.String(), "REBOOT_ORCHESTRATOR_OUTCOME=blocked") {
		t.Errorf("without JOURNAL_STREAM: msg %q stderr %s", msg, e.stderr.String())
	}
}

func TestVerifyBadConfPathReported(t *testing.T) {
	e := newTenv(t)
	bad := filepath.Join(t.TempDir(), "20-bad.conf")
	if err := os.WriteFile(bad, []byte("[Reboot]\nBogus=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := e.do("verify", bad); code != 1 || !strings.Contains(e.stdout.String(), bad+":2") || strings.Contains(e.stdout.String(), "/etc/reboot-orchestrator") {
		t.Errorf("exit %d, out %q", code, e.stdout.String())
	}
}

func TestVerifySystemdUnavailable(t *testing.T) {
	e := newTenv(t)
	e.env.NewSystemd = func(context.Context) (sysd.Systemd, error) { return nil, errors.New("no bus") }
	if code := e.do("verify"); code != 1 || !strings.Contains(e.stdout.String(), "no bus") || hasOKLine(e.stdout.String()) {
		t.Errorf("exit %d, out %q", code, e.stdout.String())
	}
}

// holdRunLock holds the run lock as a running `run` would, until the test ends.
func (e *tenv) holdRunLock() {
	e.t.Helper()
	unlock, err := host.LockRun(e.env.Paths)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(unlock)
}

func TestReleaseLockForget(t *testing.T) {
	e := newTenv(t)
	srv, hits := fleetServer(t, 200)
	e.write("/etc/machine-id", "0123456789abcdef0123456789abcdef\n")
	e.write(e.env.Paths.ConfigFile(), "[FleetLock]\nURL="+srv.URL+"\nGroup=g\n")
	if err := e.store().SetLockHeld(5); err != nil {
		t.Fatal(err)
	}
	if code := e.do("release-lock", "--forget"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, e.stderr.String())
	}
	if len(*hits) != 0 {
		t.Errorf("requests %q", *hits)
	}
	if _, held, _ := e.store().LockHeld(); held {
		t.Error("record kept")
	}
	if !strings.Contains(e.stderr.String(), "server-side lock") {
		t.Errorf("no warning: %q", e.stderr.String())
	}
	// Works without a valid config, which a stuck host may well have.
	e.write(e.env.Paths.ConfigFile(), "[Reboot]\nBogus=1\n")
	if code := e.do("release-lock", "--forget"); code != 0 {
		t.Errorf("invalid config: exit %d, stderr %q", code, e.stderr.String())
	}
}

func TestReleaseLockWithoutURLSuggestsForget(t *testing.T) {
	e := newTenv(t)
	if err := e.store().SetLockHeld(1); err != nil {
		t.Fatal(err)
	}
	if code := e.do("release-lock"); code != 1 || !strings.Contains(e.stderr.String(), "--forget") {
		t.Errorf("exit %d, stderr %q", code, e.stderr.String())
	}
}

func TestReleaseLockRefusesDuringRun(t *testing.T) {
	e := newTenv(t)
	if err := e.store().SetLockHeld(1); err != nil {
		t.Fatal(err)
	}
	e.holdRunLock()
	for _, args := range [][]string{{"release-lock"}, {"release-lock", "--forget"}} {
		if code := e.do(args...); code != 1 || !strings.Contains(e.stderr.String(), "run in progress") {
			t.Errorf("%v: exit %d, stderr %q", args, code, e.stderr.String())
		}
	}
	if _, held, _ := e.store().LockHeld(); !held {
		t.Error("record cleared")
	}
}

func TestForgetDrain(t *testing.T) {
	e := newTenv(t)
	for i, n := range []string{"a.hook", "b.hook", "c.hook"} {
		if err := e.store().AddDrain(state.DrainRecord{Hook: n, Seq: i}); err != nil {
			t.Fatal(err)
		}
	}
	drains := func() []string {
		ds, err := e.store().Drains()
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, d := range ds {
			names = append(names, d.Hook)
		}
		return names
	}
	if code := e.do("forget-drain", "b.hook"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, e.stderr.String())
	}
	if !strings.Contains(e.stderr.String(), "without running its restore") {
		t.Errorf("no warning: %q", e.stderr.String())
	}
	if got := drains(); !slices.Equal(got, []string{"a.hook", "c.hook"}) {
		t.Errorf("drains %v", got)
	}
	if code := e.do("forget-drain", "b.hook"); code != 1 || !strings.Contains(e.stderr.String(), "no drain record for b.hook") {
		t.Errorf("again: exit %d, stderr %q", code, e.stderr.String())
	}
	if code := e.do("forget-drain", "--all"); code != 0 {
		t.Fatalf("all: exit %d, stderr %q", code, e.stderr.String())
	}
	if got := drains(); len(got) != 0 {
		t.Errorf("drains %v", got)
	}
	if len(e.sys.CallLog()) != 0 {
		t.Errorf("systemd calls %q", e.sys.CallLog())
	}
	for _, args := range [][]string{{"forget-drain"}, {"forget-drain", "--all", "a.hook"}, {"forget-drain", "a.hook", "b.hook"}} {
		if code := e.do(args...); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	if code := e.do("forget-drain", "../x"); code != 1 {
		t.Errorf("../x: exit %d", code)
	}
}

func TestForgetDrainRefusesDuringRun(t *testing.T) {
	e := newTenv(t)
	if err := e.store().AddDrain(state.DrainRecord{Hook: "a.hook"}); err != nil {
		t.Fatal(err)
	}
	e.holdRunLock()
	if code := e.do("forget-drain", "--all"); code != 1 || !strings.Contains(e.stderr.String(), "run in progress") {
		t.Errorf("exit %d, stderr %q", code, e.stderr.String())
	}
	if ds, _ := e.store().Drains(); len(ds) != 1 {
		t.Errorf("drains %v", ds)
	}
}
