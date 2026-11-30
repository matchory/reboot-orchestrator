package postboot

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/clock"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/host"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
	"github.com/matchory/reboot-orchestrator/internal/sysd/fake"
	"github.com/matchory/reboot-orchestrator/internal/testutil"
)

const (
	textfileDir = "/var/lib/node_exporter/textfile"
	bootID      = "0b3c5f0e-6a9d-4c1e-9f7a-2d4b8e1c3a50"
	oldBootID   = "7d1e2f3a-4b5c-4d6e-8f90-a1b2c3d4e5f6"
	baseConfig  = "[Metrics]\nTextfileDirectory=" + textfileDir + "\n"
)

var start = time.Date(2026, 1, 2, 4, 0, 0, 0, time.UTC)

type fakeFleet struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *fakeFleet) PreReboot(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "pre-reboot")
	return f.err
}

func (f *fakeFleet) SteadyState(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "steady-state")
	return f.err
}

type env struct {
	t     *testing.T
	p     paths.Paths
	sys   *fake.Systemd
	clock *clock.Fake
	fleet *fakeFleet
	log   bytes.Buffer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{
		t:     t,
		p:     paths.Paths{Root: t.TempDir()},
		sys:   &fake.Systemd{Synced: true},
		clock: &clock.Fake{T: start},
	}
	e.config("")
	e.write(e.p.BootIDFile(), bootID+"\n")
	if err := os.MkdirAll(e.p.Abs(textfileDir), 0o755); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) write(logical, content string) {
	e.t.Helper()
	testutil.WriteFile(e.t, e.p.Abs(logical), content)
}

func (e *env) config(extra string) { e.write(e.p.ConfigFile(), baseConfig+extra) }

func (e *env) hook(name, body string) { e.write("/etc/reboot-orchestrator/hooks/"+name, body) }

func (e *env) store() *state.Store { return state.Open(e.p) }

func (e *env) postBoot() *PostBoot {
	pb := &PostBoot{Paths: e.p, Sys: e.sys, Clock: e.clock, Log: slog.New(slog.NewTextHandler(&e.log, nil))}
	if e.fleet != nil {
		pb.FleetLock = e.fleet
	}
	return pb
}

func (e *env) restore() error { return e.postBoot().Restore(context.Background()) }

func (e *env) healthCheck() error { return e.postBoot().HealthCheck(context.Background()) }

func (e *env) calls(prefix string) []string {
	var out []string
	for _, c := range e.sys.CallLog() {
		if strings.HasPrefix(c, prefix) {
			out = append(out, c)
		}
	}
	return out
}

// metric returns the value of the named metric; ok is false if it is absent.
func (e *env) metric(name string) (v float64, ok bool) {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.p.Abs(textfileDir), metricsFile))
	if err != nil {
		return 0, false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if rest, found := strings.CutPrefix(l, name+" "); found {
			v, err := strconv.ParseFloat(rest, 64)
			if err != nil {
				e.t.Fatal(err)
			}
			return v, true
		}
	}
	return 0, false
}

func (e *env) wantMetrics(success float64, ts int64) {
	e.t.Helper()
	if v, ok := e.metric("reboot_orchestrator_health_check_success"); !ok || v != success {
		e.t.Fatalf("health_check_success = %v (present %v), want %v", v, ok, success)
	}
	if v, ok := e.metric("reboot_orchestrator_last_health_check_success_timestamp_seconds"); !ok || v != float64(ts) {
		e.t.Fatalf("last success timestamp = %v (present %v), want %v", v, ok, ts)
	}
}

func (e *env) lastHealthOK() int64 {
	e.t.Helper()
	v, err := e.store().LastHealthOK()
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (e *env) lockHeld() bool {
	e.t.Helper()
	_, held, err := e.store().LockHeld()
	if err != nil {
		e.t.Fatal(err)
	}
	return held
}

func (e *env) addDrain(name string, seq int) sysd.ExecSpec {
	e.t.Helper()
	spec := sysd.ExecSpec{
		Unit:           hook.TransientUnitName(hook.Drain, "restore", name),
		Argv:           []string{"/usr/bin/restore-" + strings.TrimSuffix(name, ".hook"), "--now"},
		Env:            []string{"REBOOT_ORCHESTRATOR_PHASE=drain", "REBOOT_ORCHESTRATOR_ACTION=restore"},
		Timeout:        90 * time.Second,
		StateDirectory: "reboot-orchestrator/hooks/" + name,
	}
	if err := e.store().AddDrain(state.DrainRecord{Hook: name, Seq: seq, Restore: spec}); err != nil {
		e.t.Fatal(err)
	}
	return spec
}

func (e *env) drains() []string {
	e.t.Helper()
	names, err := e.store().PendingRestores()
	if err != nil {
		e.t.Fatal(err)
	}
	return names
}

func restoreUnit(name string) string { return hook.TransientUnitName(hook.Drain, "restore", name) }

func healthUnit(name string) string { return hook.TransientUnitName(hook.Health, "start", name) }

func healthHook(argv0 string) string {
	return "[Hook]\nPhase=health\nExecStart=" + argv0 + "\n"
}

func wantErr(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), substr) {
		t.Fatalf("err = %v, want one containing %q", err, substr)
	}
}

func sleeps(n int, d time.Duration) []time.Duration {
	out := make([]time.Duration, n)
	for i := range out {
		out[i] = d
	}
	return out
}

// ---- restore ----

func TestRestoreReverseOrderAndClears(t *testing.T) {
	e := newEnv(t)
	e.addDrain("a.hook", 0)
	e.addDrain("b.hook", 1)
	e.addDrain("c.hook", 2)
	if err := e.restore(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"run " + restoreUnit("c.hook") + " /usr/bin/restore-c",
		"run " + restoreUnit("b.hook") + " /usr/bin/restore-b",
		"run " + restoreUnit("a.hook") + " /usr/bin/restore-a",
	}
	if got := e.calls("run "); !slices.Equal(got, want) {
		t.Fatalf("calls %q, want %q", got, want)
	}
	if d := e.drains(); len(d) != 0 {
		t.Fatalf("records left: %v", d)
	}
	if len(e.clock.Sleeps) != 0 {
		t.Fatalf("slept %v", e.clock.Sleeps)
	}
}

func TestRestoreRefusesDuringRun(t *testing.T) {
	e := newEnv(t)
	e.addDrain("a.hook", 0)
	unlock, err := host.LockRun(e.p)
	if err != nil {
		t.Fatal(err)
	}
	wantErr(t, e.restore(), "run or health check in progress")
	if c := e.sys.CallLog(); len(c) != 0 {
		t.Fatalf("systemd calls %q", c)
	}
	unlock()
	// The lock is not kept while restoring: a run only blocks on the records.
	if err := e.restore(); err != nil {
		t.Fatal(err)
	}
	unlock, err = host.LockRun(e.p)
	if err != nil {
		t.Fatalf("run lock left held: %v", err)
	}
	unlock()
}

// restoreOnSleep runs the restore command while the health check waits, as
// the restore service does when the health check starts first.
type restoreOnSleep struct {
	*clock.Fake
	e   *env
	err error
}

func (c *restoreOnSleep) Sleep(ctx context.Context, d time.Duration) error {
	if len(c.Sleeps) == 0 {
		c.err = c.e.restore()
	}
	return c.Fake.Sleep(ctx, d)
}

func TestRestoreProceedsDuringHealthCheck(t *testing.T) {
	e := newEnv(t)
	e.addDrain("a.hook", 0)
	pb := e.postBoot()
	c := &restoreOnSleep{Fake: e.clock, e: e}
	pb.Clock = c
	if err := pb.HealthCheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.err != nil {
		t.Fatalf("restore: %v", c.err)
	}
	if recs, err := e.store().Drains(); err != nil || len(recs) != 0 {
		t.Fatalf("drain records %v, %v", recs, err)
	}
}

func TestRestoreNothingRecorded(t *testing.T) {
	e := newEnv(t)
	if err := e.restore(); err != nil {
		t.Fatal(err)
	}
	if c := e.calls("run "); len(c) != 0 {
		t.Fatalf("ran %q", c)
	}
}

func TestRestoreRetriesUntilSuccess(t *testing.T) {
	e := newEnv(t)
	e.addDrain("a.hook", 0)
	e.addDrain("b.hook", 1)
	e.sys.Results = map[string][]sysd.ExecResult{
		restoreUnit("a.hook"): {{ExitCode: 1}, {ExitCode: 75}, {ExitCode: 0}},
	}
	if err := e.restore(); err != nil {
		t.Fatal(err)
	}
	if d := e.drains(); len(d) != 0 {
		t.Fatalf("records left: %v", d)
	}
	if !slices.Equal(e.clock.Sleeps, sleeps(2, 15*time.Second)) {
		t.Fatalf("sleeps %v", e.clock.Sleeps)
	}
	// b succeeded in the first pass and is not run again.
	if n := len(e.calls("run " + restoreUnit("b.hook"))); n != 1 {
		t.Fatalf("b ran %d times", n)
	}
	if n := len(e.calls("run " + restoreUnit("a.hook"))); n != 3 {
		t.Fatalf("a ran %d times", n)
	}
}

func TestRestoreGivesUp(t *testing.T) {
	e := newEnv(t)
	e.config("[Timeouts]\nHealthCheckSec=60s\n")
	e.addDrain("a.hook", 0)
	e.addDrain("b.hook", 1)
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		if s.Unit == restoreUnit("a.hook") {
			return sysd.ExecResult{TimedOut: true}, nil
		}
		return sysd.ExecResult{ExitCode: 3}, nil
	}
	err := e.restore()
	wantErr(t, err, "restore a.hook killed after 90s")
	wantErr(t, err, "restore b.hook exited 3")
	if d := e.drains(); !slices.Equal(d, []string{"a.hook", "b.hook"}) {
		t.Fatalf("records %v", d)
	}
	if elapsed := e.clock.T.Sub(start); elapsed > 60*time.Second {
		t.Fatalf("retried for %s", elapsed)
	}
	if n := len(e.calls("run " + restoreUnit("a.hook"))); n != 5 {
		t.Fatalf("a ran %d times, want 5 (at 0, 15, 30, 45, 60s)", n)
	}
}

func TestRestoreReasonFile(t *testing.T) {
	e := newEnv(t)
	e.config("[Timeouts]\nHealthCheckSec=10s\n")
	spec := e.addDrain("a.hook", 0)
	reason := e.p.Abs("/run/reboot-orchestrator/reason/" + spec.Unit)
	e.sys.OnRun = func(sysd.ExecSpec) (sysd.ExecResult, error) {
		if err := os.WriteFile(reason, []byte("index still closed\n"), 0o644); err != nil {
			t.Error(err)
		}
		return sysd.ExecResult{ExitCode: 1}, nil
	}
	wantErr(t, e.restore(), "restore a.hook: index still closed")
}

func TestRestoreUsesRecordedSpecWhenHookGone(t *testing.T) {
	e := newEnv(t)
	recorded := e.addDrain("a.hook", 0)
	var got []sysd.ExecSpec
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		got = append(got, s)
		return sysd.ExecResult{}, nil
	}
	if err := e.restore(); err != nil {
		t.Fatal(err)
	}
	recorded.Env = append(recorded.Env, "REBOOT_ORCHESTRATOR_RESTORE=after-boot")
	if len(got) != 1 || !reflect.DeepEqual(got[0], recorded) {
		t.Fatalf("ran %+v, want the recorded %+v", got, recorded)
	}
}

func TestRestoreRunsWithInvalidConfig(t *testing.T) {
	e := newEnv(t)
	e.config("[Reboot]\nNoSuchKey=1\n")
	e.addDrain("a.hook", 0)
	if err := e.restore(); err != nil {
		t.Fatal(err)
	}
	if d := e.drains(); len(d) != 0 {
		t.Fatalf("records left: %v", d)
	}
	if !strings.Contains(e.log.String(), "config") {
		t.Fatalf("config error not logged: %s", e.log.String())
	}
}

// ---- health check ----

func TestHealthFirstAttempt(t *testing.T) {
	e := newEnv(t)
	e.hook("a.hook", healthHook("/usr/bin/a"))
	if err := e.healthCheck(); err != nil {
		t.Fatal(err)
	}
	if got := e.calls("run "); !slices.Equal(got, []string{"run " + healthUnit("a.hook") + " /usr/bin/a"}) {
		t.Fatalf("calls %q", got)
	}
	e.wantMetrics(1, start.Unix())
	if e.lastHealthOK() != start.Unix() {
		t.Fatalf("last health ok %d", e.lastHealthOK())
	}
}

func TestHealthAlwaysFailsKeepsOldTimestamp(t *testing.T) {
	e := newEnv(t)
	e.config("[Timeouts]\nHealthCheckSec=60s\n")
	e.hook("a.hook", healthHook("/usr/bin/a"))
	if err := e.store().SetLastHealthOK(1000); err != nil {
		t.Fatal(err)
	}
	e.sys.OnRun = func(sysd.ExecSpec) (sysd.ExecResult, error) { return sysd.ExecResult{ExitCode: 2}, nil }
	wantErr(t, e.healthCheck(), "health a.hook exited 2")
	e.wantMetrics(0, 1000)
	if e.lastHealthOK() != 1000 {
		t.Fatalf("last health ok %d", e.lastHealthOK())
	}
}

func TestHealthFirstBootFailTimestampZero(t *testing.T) {
	e := newEnv(t)
	e.config("[Timeouts]\nHealthCheckSec=15s\n")
	e.hook("a.hook", healthHook("/usr/bin/a"))
	e.sys.OnRun = func(sysd.ExecSpec) (sysd.ExecResult, error) { return sysd.ExecResult{ExitCode: 1}, nil }
	if err := e.healthCheck(); err == nil {
		t.Fatal("passed")
	}
	e.wantMetrics(0, 0)
}

func TestHealthFailedServiceFails(t *testing.T) {
	t.Run("foreign", func(t *testing.T) {
		e := newEnv(t)
		e.config("[Timeouts]\nHealthCheckSec=15s\n")
		e.sys.Failed = []string{"docker.service"}
		wantErr(t, e.healthCheck(), "docker.service")
		e.wantMetrics(0, 0)
	})
	t.Run("own transient units", func(t *testing.T) {
		e := newEnv(t)
		e.sys.Failed = []string{
			"reboot-orchestrator-precondition-start-x.service",
			"reboot-orchestrator-drain-start-x.service",
			"reboot-orchestrator-drain-restore-x.service",
			"reboot-orchestrator-health-start-x.service",
			"reboot-orchestrator-sentinel.service",
			"reboot-orchestrator-sentinel-metrics.service",
			"reboot-orchestrator-stop-batch.service",
		}
		if err := e.healthCheck(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("own restore service", func(t *testing.T) {
		e := newEnv(t)
		e.config("[Timeouts]\nHealthCheckSec=10s\n")
		e.sys.Failed = []string{"reboot-orchestrator-restore.service"}
		wantErr(t, e.healthCheck(), "failed units: reboot-orchestrator-restore.service")
	})
	t.Run("FailOnFailedUnits=no", func(t *testing.T) {
		e := newEnv(t)
		e.config("[HealthCheck]\nFailOnFailedUnits=no\n")
		e.sys.Failed = []string{"docker.service"}
		if err := e.healthCheck(); err != nil {
			t.Fatal(err)
		}
		if c := e.calls("failed"); len(c) != 0 {
			t.Fatalf("listed failed units: %q", c)
		}
	})
}

func TestHealthRetriesUntilHealthy(t *testing.T) {
	e := newEnv(t)
	e.hook("a.hook", healthHook("/usr/bin/a"))
	e.sys.Results = map[string][]sysd.ExecResult{healthUnit("a.hook"): {{ExitCode: 75}, {ExitCode: 1}, {}}}
	if err := e.healthCheck(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(e.clock.Sleeps, sleeps(2, 15*time.Second)) {
		t.Fatalf("sleeps %v", e.clock.Sleeps)
	}
	e.wantMetrics(1, start.Add(30*time.Second).Unix())
}

func TestHealthClockNeverSyncs(t *testing.T) {
	e := newEnv(t)
	e.sys.Synced = false
	if err := e.healthCheck(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(e.clock.Sleeps, sleeps(8, 15*time.Second)) {
		t.Fatalf("sleeps %v", e.clock.Sleeps)
	}
	ts := start.Add(2 * time.Minute).Unix()
	if e.lastHealthOK() != ts {
		t.Fatalf("last health ok %d, want %d", e.lastHealthOK(), ts)
	}
	e.wantMetrics(1, ts)
}

func TestHealthOrderFirstFailureStops(t *testing.T) {
	e := newEnv(t)
	e.config("[Timeouts]\nHealthCheckSec=30s\n")
	e.hook("a.hook", healthHook("/usr/bin/a"))
	e.hook("b.hook", healthHook("/usr/bin/b")+"After=a.hook\n")
	e.hook("c.hook", healthHook("/usr/bin/c")+"After=b.hook\n")
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		if s.Unit == healthUnit("b.hook") {
			return sysd.ExecResult{ExitCode: 1}, nil
		}
		return sysd.ExecResult{}, nil
	}
	wantErr(t, e.healthCheck(), "health b.hook exited 1")
	attempt := []string{
		"run " + healthUnit("a.hook") + " /usr/bin/a",
		"run " + healthUnit("b.hook") + " /usr/bin/b",
	}
	want := slices.Concat(attempt, attempt, attempt)
	if got := e.calls("run "); !slices.Equal(got, want) {
		t.Fatalf("calls %q, want %q", got, want)
	}
}

func TestHealthDeadlineWallClock(t *testing.T) {
	e := newEnv(t)
	e.config("[Timeouts]\nHealthCheckSec=60s\n")
	e.hook("a.hook", healthHook("/usr/bin/a"))
	e.sys.OnRun = func(sysd.ExecSpec) (sysd.ExecResult, error) { return sysd.ExecResult{ExitCode: 1}, nil }
	if err := e.healthCheck(); err == nil {
		t.Fatal("passed")
	}
	if n := len(e.calls("run ")); n != 5 {
		t.Fatalf("%d attempts, want 5", n)
	}
	if elapsed := e.clock.T.Sub(start); elapsed > 60*time.Second {
		t.Fatalf("retried for %s", elapsed)
	}
}

func TestHealthHookTimeoutFails(t *testing.T) {
	e := newEnv(t)
	e.config("[Timeouts]\nHealthCheckSec=15s\nHealthSec=20s\n")
	e.hook("a.hook", healthHook("/usr/bin/a"))
	var timeouts []time.Duration
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		timeouts = append(timeouts, s.Timeout)
		return sysd.ExecResult{TimedOut: true}, nil
	}
	wantErr(t, e.healthCheck(), "health a.hook killed after 20s")
	if len(timeouts) == 0 || timeouts[0] != 20*time.Second {
		t.Fatalf("timeouts %v", timeouts)
	}
}

func TestHealthHookReasonFile(t *testing.T) {
	e := newEnv(t)
	e.config("[Timeouts]\nHealthCheckSec=10s\n")
	e.hook("a.hook", healthHook("/usr/bin/a"))
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		var file string
		for _, kv := range s.Env {
			if v, ok := strings.CutPrefix(kv, "REBOOT_ORCHESTRATOR_REASON_FILE="); ok {
				file = v
			}
		}
		if err := os.WriteFile(e.p.Abs(file), []byte("cluster red\n"), 0o644); err != nil {
			t.Error(err)
		}
		return sysd.ExecResult{ExitCode: 1}, nil
	}
	wantErr(t, e.healthCheck(), "health a.hook: cluster red")
}

func TestHealthSameBootFails(t *testing.T) {
	setup := func(t *testing.T, recordedBoot string, lastReboot, lastOK int64) *env {
		e := newEnv(t)
		e.hook("a.hook", healthHook("/usr/bin/a"))
		st := e.store()
		if err := st.SetBootID(recordedBoot); err != nil {
			t.Fatal(err)
		}
		if err := st.SetLastReboot(lastReboot); err != nil {
			t.Fatal(err)
		}
		if lastOK != 0 {
			if err := st.SetLastHealthOK(lastOK); err != nil {
				t.Fatal(err)
			}
		}
		return e
	}
	t.Run("same boot after a recorded reboot", func(t *testing.T) {
		e := setup(t, bootID, 2000, 1000)
		wantErr(t, e.healthCheck(), "reboot did not happen")
		if c := e.calls("run "); len(c) != 0 {
			t.Fatalf("ran %q", c)
		}
		e.wantMetrics(0, 1000)
		if len(e.clock.Sleeps) != 0 {
			t.Fatalf("retried: %v", e.clock.Sleeps)
		}
	})
	t.Run("new boot", func(t *testing.T) {
		e := setup(t, oldBootID, 2000, 1000)
		if err := e.healthCheck(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("same boot, success stamped after the reboot time", func(t *testing.T) {
		e := setup(t, bootID, 1000, 2000)
		wantErr(t, e.healthCheck(), "reboot did not happen")
		if c := e.calls("run "); len(c) != 0 {
			t.Fatalf("ran %q", c)
		}
	})
	t.Run("no recorded boot id, reboot already checked", func(t *testing.T) {
		e := setup(t, oldBootID, 1000, 2000)
		if err := e.store().ClearBootID(); err != nil {
			t.Fatal(err)
		}
		if err := e.healthCheck(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("no recorded boot id", func(t *testing.T) {
		e := setup(t, oldBootID, 2000, 1000)
		if err := e.store().ClearBootID(); err != nil {
			t.Fatal(err)
		}
		wantErr(t, e.healthCheck(), "no recorded boot id for the pending reboot")
		e.wantMetrics(0, 1000)
	})
	t.Run("boot id unreadable", func(t *testing.T) {
		e := setup(t, oldBootID, 2000, 1000)
		if err := os.Remove(e.p.Abs(e.p.BootIDFile())); err != nil {
			t.Fatal(err)
		}
		wantErr(t, e.healthCheck(), "boot id")
	})
}

func TestHealthRestorePendingFails(t *testing.T) {
	e := newEnv(t)
	e.config("[Timeouts]\nHealthCheckSec=60s\n")
	e.addDrain("a.hook", 0)
	e.addDrain("b.hook", 1)
	e.hook("h.hook", healthHook("/usr/bin/h"))
	wantErr(t, e.healthCheck(), "restore pending: a.hook, b.hook")
	if c := e.calls("run "); len(c) != 0 {
		t.Fatalf("ran %q", c)
	}
	if !slices.Equal(e.clock.Sleeps, sleeps(4, 15*time.Second)) {
		t.Fatalf("sleeps %v", e.clock.Sleeps)
	}
	e.wantMetrics(0, 0)
}

// clearAfter removes the drain records on its n-th sleep, as a restore
// finishing while the health check waits.
type clearAfter struct {
	*clock.Fake
	e *env
	n int
}

func (c *clearAfter) Sleep(ctx context.Context, d time.Duration) error {
	if err := c.Fake.Sleep(ctx, d); err != nil {
		return err
	}
	if c.n--; c.n == 0 {
		if err := c.e.store().RemoveDrain("a.hook"); err != nil {
			c.e.t.Fatal(err)
		}
	}
	return nil
}

func TestHealthWaitsForRestore(t *testing.T) {
	e := newEnv(t)
	e.addDrain("a.hook", 0)
	e.hook("h.hook", healthHook("/usr/bin/h"))
	pb := e.postBoot()
	pb.Clock = &clearAfter{Fake: e.clock, e: e, n: 2}
	if err := pb.HealthCheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(e.clock.Sleeps, sleeps(2, 15*time.Second)) {
		t.Fatalf("sleeps %v", e.clock.Sleeps)
	}
	if c := e.calls("run "); len(c) != 1 {
		t.Fatalf("ran %q, want once after the restore", c)
	}
	e.wantMetrics(1, start.Add(30*time.Second).Unix())
}

func TestHealthWaitsOutRun(t *testing.T) {
	e := newEnv(t)
	if err := e.store().SetLockHeld(500); err != nil {
		t.Fatal(err)
	}
	e.fleet = &fakeFleet{}
	unlock, err := host.LockRun(e.p)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	wantErr(t, e.healthCheck(), "run or health check in progress")
	if _, ok := e.metric("reboot_orchestrator_health_check_success"); ok {
		t.Fatal("metrics written")
	}
	if e.lastHealthOK() != 0 || !e.lockHeld() || len(e.fleet.calls) != 0 {
		t.Fatal("state touched")
	}
	if c := e.sys.CallLog(); len(c) != 0 {
		t.Fatalf("systemd calls %q", c)
	}
}

func TestHealthNTPWaitInterrupted(t *testing.T) {
	e := newEnv(t)
	e.sys.Synced = false
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	wantErr(t, e.postBoot().HealthCheck(ctx), "context canceled")
	if e.lastHealthOK() != 0 {
		t.Fatal("success recorded")
	}
	e.wantMetrics(0, 0)
}

func TestHealthTargetMember(t *testing.T) {
	const target = "reboot-orchestrator-health.target"
	t.Run("failed", func(t *testing.T) {
		e := newEnv(t)
		e.config("[Timeouts]\nHealthCheckSec=10s\n")
		e.sys.Wants = map[string][]string{target: {"web-ok.service"}}
		e.sys.Units = map[string]sysd.UnitInfo{"web-ok.service": {Type: "oneshot", Result: "failed"}}
		wantErr(t, e.healthCheck(), "health web-ok.service failed with result failed")
		if c := e.calls("resetfailed "); !slices.Equal(c, []string{"resetfailed web-ok.service"}) {
			t.Fatalf("reset %q", c)
		}
	})
	t.Run("exit status", func(t *testing.T) {
		e := newEnv(t)
		e.config("[Timeouts]\nHealthCheckSec=10s\n")
		e.sys.Wants = map[string][]string{target: {"web-ok.service"}}
		e.sys.Units = map[string]sysd.UnitInfo{"web-ok.service": {Type: "oneshot", ExecMainStatus: 4}}
		wantErr(t, e.healthCheck(), "health web-ok.service exited 4")
	})
	t.Run("passes, ordered with hooks", func(t *testing.T) {
		e := newEnv(t)
		e.hook("a.hook", healthHook("/usr/bin/a")+"After=web-ok.service\n")
		e.sys.Wants = map[string][]string{target: {"web-ok.service"}}
		e.sys.Units = map[string]sysd.UnitInfo{"web-ok.service": {Type: "oneshot"}}
		if err := e.healthCheck(); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range e.sys.CallLog() {
			if strings.HasPrefix(c, "startwait ") || strings.HasPrefix(c, "run ") {
				got = append(got, c)
			}
		}
		want := []string{"startwait web-ok.service", "run " + healthUnit("a.hook") + " /usr/bin/a"}
		if !slices.Equal(got, want) {
			t.Fatalf("calls %q, want %q", got, want)
		}
	})
	t.Run("unresolvable User= still runs", func(t *testing.T) {
		e := newEnv(t)
		e.sys.Wants = map[string][]string{target: {"web-ok.service"}}
		e.sys.Units = map[string]sysd.UnitInfo{"web-ok.service": {Type: "oneshot", User: "no-such-user-xyz"}}
		if err := e.healthCheck(); err != nil {
			t.Fatal(err)
		}
		if c := e.calls("startwait "); len(c) != 1 {
			t.Fatalf("calls %q", e.sys.CallLog())
		}
	})
	t.Run("RemainAfterExit rejected", func(t *testing.T) {
		e := newEnv(t)
		e.config("[Timeouts]\nHealthCheckSec=10s\n")
		e.sys.Wants = map[string][]string{target: {"web-ok.service"}}
		e.sys.Units = map[string]sysd.UnitInfo{"web-ok.service": {Type: "oneshot", RemainAfterExit: true}}
		wantErr(t, e.healthCheck(), "RemainAfterExit")
		if c := e.calls("startwait "); len(c) != 0 {
			t.Fatalf("started %q", c)
		}
	})
}

func TestHealthInvalidConfigFails(t *testing.T) {
	e := newEnv(t)
	e.config("[Reboot]\nNoSuchKey=1\n")
	wantErr(t, e.healthCheck(), "config")
	if e.lastHealthOK() != 0 {
		t.Fatal("recorded success")
	}
}

func TestHealthReleasesLockAfterDelay(t *testing.T) {
	setup := func(t *testing.T) *env {
		e := newEnv(t)
		e.config("[FleetLock]\nLockReleaseDelaySec=2min\n[Timeouts]\nHealthCheckSec=15s\n")
		e.fleet = &fakeFleet{}
		if err := e.store().SetLockHeld(500); err != nil {
			t.Fatal(err)
		}
		return e
	}
	t.Run("healthy", func(t *testing.T) {
		e := setup(t)
		var atRelease time.Time
		pb := e.postBoot()
		pb.FleetLock = steadyHook{e.fleet, func() { atRelease = e.clock.T }}
		if err := pb.HealthCheck(context.Background()); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(e.clock.Sleeps, []time.Duration{2 * time.Minute}) {
			t.Fatalf("sleeps %v", e.clock.Sleeps)
		}
		if !atRelease.Equal(start.Add(2 * time.Minute)) {
			t.Fatalf("released at %s", atRelease)
		}
		if !slices.Equal(e.fleet.calls, []string{"steady-state"}) {
			t.Fatalf("fleet calls %q", e.fleet.calls)
		}
		if e.lockHeld() {
			t.Fatal("lock record kept")
		}
		// The success time is the check's, not the release's.
		e.wantMetrics(1, start.Unix())
	})
	t.Run("unhealthy", func(t *testing.T) {
		e := setup(t)
		e.sys.Failed = []string{"docker.service"}
		if err := e.healthCheck(); err == nil {
			t.Fatal("passed")
		}
		if len(e.fleet.calls) != 0 {
			t.Fatalf("fleet calls %q", e.fleet.calls)
		}
		if !e.lockHeld() {
			t.Fatal("lock record cleared")
		}
	})
	t.Run("release fails", func(t *testing.T) {
		e := setup(t)
		e.fleet.err = errors.New("HTTP 500")
		wantErr(t, e.healthCheck(), "HTTP 500")
		if !e.lockHeld() {
			t.Fatal("lock record cleared")
		}
		if e.lastHealthOK() != start.Unix() {
			t.Fatal("health result not recorded")
		}
		e.wantMetrics(1, start.Unix())
	})
	t.Run("no fleet lock configured", func(t *testing.T) {
		e := setup(t)
		e.fleet = nil
		wantErr(t, e.healthCheck(), "fleet lock")
		if !e.lockHeld() {
			t.Fatal("lock record cleared")
		}
		e.wantMetrics(1, start.Unix())
	})
	t.Run("no lock record", func(t *testing.T) {
		e := newEnv(t)
		e.fleet = &fakeFleet{}
		if err := e.healthCheck(); err != nil {
			t.Fatal(err)
		}
		if len(e.fleet.calls) != 0 || len(e.clock.Sleeps) != 0 {
			t.Fatalf("fleet calls %q, sleeps %v", e.fleet.calls, e.clock.Sleeps)
		}
	})
}

// steadyHook observes the moment of the release.
type steadyHook struct {
	*fakeFleet
	at func()
}

func (s steadyHook) SteadyState(ctx context.Context) error {
	s.at()
	return s.fakeFleet.SteadyState(ctx)
}

func restoreEnvOf(t *testing.T, e *env, rec state.DrainRecord) []string {
	t.Helper()
	if err := e.store().AddDrain(rec); err != nil {
		t.Fatal(err)
	}
	var got []string
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		got = s.Env
		return sysd.ExecResult{}, nil
	}
	if err := e.restore(); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestRestoreContextAfterBoot(t *testing.T) {
	e := newEnv(t)
	spec := sysd.ExecSpec{Unit: restoreUnit("a.hook"), Argv: []string{"/usr/bin/restore-a"}, Timeout: time.Minute}
	env := restoreEnvOf(t, e, state.DrainRecord{Hook: "a.hook", Restore: spec, BootID: "old-boot"})
	if !slices.Contains(env, "REBOOT_ORCHESTRATOR_RESTORE=after-boot") {
		t.Fatalf("env %v", env)
	}
}

func TestRestoreContextSameBoot(t *testing.T) {
	e := newEnv(t)
	spec := sysd.ExecSpec{Unit: restoreUnit("a.hook"), Argv: []string{"/usr/bin/restore-a"}, Timeout: time.Minute}
	env := restoreEnvOf(t, e, state.DrainRecord{Hook: "a.hook", Restore: spec, BootID: bootID})
	if !slices.Contains(env, "REBOOT_ORCHESTRATOR_RESTORE=aborted") {
		t.Fatalf("env %v", env)
	}
}

func TestRestoreContextOldRecord(t *testing.T) {
	e := newEnv(t)
	spec := sysd.ExecSpec{Unit: restoreUnit("a.hook"), Argv: []string{"/usr/bin/restore-a"}, Timeout: time.Minute}
	env := restoreEnvOf(t, e, state.DrainRecord{Hook: "a.hook", Restore: spec})
	if !slices.Contains(env, "REBOOT_ORCHESTRATOR_RESTORE=after-boot") {
		t.Fatalf("env %v", env)
	}
}
