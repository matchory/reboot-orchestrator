package runner

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/host"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
	"github.com/matchory/reboot-orchestrator/internal/sysd/fake"
)

const (
	preHook   = "[Hook]\nPhase=precondition\nExecStart=/usr/bin/check\n"
	drainHook = "[Hook]\nPhase=drain\nExecStart=/usr/bin/drain\nExecRestore=/usr/bin/restore\n"
)

var (
	preUnit   = hook.TransientUnitName(hook.Precondition, "start", "x.hook")
	drainUnit = hook.TransientUnitName(hook.Drain, "start", "d.hook")
)

func at(h, m int) time.Time { return time.Date(2026, 1, 2, h, m, 0, 0, time.UTC) }

func want(t *testing.T, got Report, outcome Outcome, reason string) {
	t.Helper()
	if got.Outcome != outcome || got.Reason != reason {
		t.Fatalf("got %s %q, want %s %q", got.Outcome, got.Reason, outcome, reason)
	}
}

func (e *env) exitCodes(codes ...int) {
	var rs []sysd.ExecResult
	for _, c := range codes {
		rs = append(rs, sysd.ExecResult{ExitCode: c})
	}
	e.sys.Results = map[string][]sysd.ExecResult{preUnit: rs}
}

func TestNotRequired(t *testing.T) {
	e := newEnv(t)
	os.Remove(e.p.Abs("/run/reboot-required"))
	if err := e.store().SetConsecutiveUnsuccessful(3); err != nil {
		t.Fatal(err)
	}
	r := e.run(Options{})
	if r.Outcome != NotRequired {
		t.Fatalf("got %+v", r)
	}
	if e.counter() != 0 {
		t.Fatalf("counter %d", e.counter())
	}
	if e.metric("reboot_orchestrator_consecutive_unsuccessful_runs") != "reboot_orchestrator_consecutive_unsuccessful_runs 0" {
		t.Fatalf("metric %q", e.metric("reboot_orchestrator_consecutive_unsuccessful_runs"))
	}
}

func TestPausedResetsCounter(t *testing.T) {
	e := newEnv(t)
	s := e.store()
	if err := s.SetConsecutiveUnsuccessful(2); err != nil {
		t.Fatal(err)
	}
	if err := s.Pause("db migration", 1); err != nil {
		t.Fatal(err)
	}
	r := e.run(Options{})
	if r.Outcome != Paused || !strings.Contains(r.Reason, "db migration") {
		t.Fatalf("got %+v", r)
	}
	if e.counter() != 0 {
		t.Fatalf("counter %d", e.counter())
	}
}

func TestInvalidConfigFails(t *testing.T) {
	e := newEnv(t)
	e.config("[Reboot]\nBogusKey=1\n")
	r := e.run(Options{})
	if r.Outcome != Failed || !strings.Contains(r.Reason, "BogusKey") {
		t.Fatalf("got %+v", r)
	}
}

func TestInvalidHookBlocks(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook)
	e.hook("bad.hook", "[Hook]\nPhase=nonsense\n")
	r := e.run(Options{})
	if r.Outcome != Blocked || !strings.Contains(r.Reason, "bad.hook") {
		t.Fatalf("got %+v", r)
	}
	if got := e.calls("run "); len(got) != 0 {
		t.Fatalf("hooks ran: %v", got)
	}
}

func TestRequireHooksEmptyBlocks(t *testing.T) {
	e := newEnv(t)
	e.config("[Reboot]\nMaintenanceWindow=01:00 3h\nRequireHooks=drain\n")
	r := e.run(Options{})
	if r.Outcome != Blocked || !strings.Contains(r.Reason, "drain") {
		t.Fatalf("got %+v", r)
	}
}

func TestInhibitorRetries(t *testing.T) {
	e := newEnv(t)
	e.sys.InhibitorsList = []sysd.Inhibitor{{What: "shutdown:sleep", Who: "backup", Why: "copying", Mode: "block"}}
	e.clock.onSleep = func(int) { e.sys.Update(func(f *fake.Systemd) { f.InhibitorsList = nil }) }
	r := e.run(Options{})
	want(t, r, Rebooting, "rebooting now")
	if !slices.Equal(e.clock.Sleeps, []time.Duration{5 * time.Minute, 40 * time.Second}) {
		t.Fatalf("sleeps %v", e.clock.Sleeps)
	}
}

func TestPreconditionFailBlocks(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook)
	e.hook("d.hook", drainHook)
	e.exitCodes(3)
	want(t, e.run(Options{}), Blocked, "precondition x.hook exited 3")
	if got := e.calls("run " + drainUnit); len(got) != 0 {
		t.Fatalf("drain ran: %v", got)
	}
}

func TestPrecondition75Retries(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook)
	e.exitCodes(75, 0)
	want(t, e.run(Options{}), Rebooting, "rebooting now")
	if len(e.clock.Sleeps) != 2 || len(e.calls("run "+preUnit)) != 2 {
		t.Fatalf("sleeps %v calls %v", e.clock.Sleeps, e.sys.CallLog())
	}
}

func TestPrecondition75UntilCutoff(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook)
	var last time.Time
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		last = e.clock.Now()
		return sysd.ExecResult{ExitCode: 75}, nil
	}
	r := e.run(Options{})
	want(t, r, WindowClosed, "precondition x.hook exited 75")
	limit := at(4, 0).Add(-(30*time.Minute + 40*time.Second))
	if last.After(limit) {
		t.Fatalf("last attempt %s after %s", last, limit)
	}
	if !last.Add(5 * time.Minute).After(limit) {
		t.Fatalf("gave up early: last attempt %s", last)
	}
}

func TestReasonFromReasonFile(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook)
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		for _, kv := range s.Env {
			if f, ok := strings.CutPrefix(kv, "REBOOT_ORCHESTRATOR_REASON_FILE="); ok {
				if err := os.WriteFile(e.p.Abs(f), []byte("cluster yellow\nmore detail\n"), 0o644); err != nil {
					t.Error(err)
				}
			}
		}
		return sysd.ExecResult{ExitCode: 1}, nil
	}
	want(t, e.run(Options{}), Blocked, "precondition x.hook: cluster yellow")
}

func TestPreconditionSpec(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook+"TimeoutSec=10s\n")
	var got sysd.ExecSpec
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		got = s
		if fi, err := os.Stat(e.p.Abs("/run/reboot-orchestrator/reason/" + preUnit)); err != nil || fi.Size() != 0 {
			t.Errorf("reason file not created empty: %v", err)
		}
		return sysd.ExecResult{}, nil
	}
	e.run(Options{})
	wantEnv := []string{
		"REBOOT_ORCHESTRATOR_PHASE=precondition",
		"REBOOT_ORCHESTRATOR_ACTION=start",
		"REBOOT_ORCHESTRATOR_REASON_FILE=/run/reboot-orchestrator/reason/" + preUnit,
	}
	if got.Unit != preUnit || !slices.Equal(got.Argv, []string{"/usr/bin/check"}) || !slices.Equal(got.Env, wantEnv) ||
		got.StateDirectory != "reboot-orchestrator/hooks/x.hook" || got.Timeout != 10*time.Second {
		t.Fatalf("spec %+v", got)
	}
}

func TestPreconditionTimeout(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook)
	e.sys.Results = map[string][]sysd.ExecResult{preUnit: {{TimedOut: true}}}
	want(t, e.run(Options{}), Blocked, "precondition x.hook killed after 300s")
}

func TestTargetPreconditionMember(t *testing.T) {
	e := newEnv(t)
	e.sys.Wants = map[string][]string{"reboot-orchestrator-precondition.target": {"db-ok.service"}}
	e.sys.Units = map[string]sysd.UnitInfo{"db-ok.service": {Type: "oneshot", ExecMainStatus: 1, After: []string{"basic.target"}}}
	want(t, e.run(Options{}), Blocked, "precondition db-ok.service exited 1")
	if got := e.calls("resetfailed db-ok.service"); len(got) != 1 {
		t.Fatalf("calls %v", e.sys.CallLog())
	}
}

func TestTargetMemberNotOneshot(t *testing.T) {
	e := newEnv(t)
	e.sys.Wants = map[string][]string{"reboot-orchestrator-precondition.target": {"web.service"}}
	e.sys.Units = map[string]sysd.UnitInfo{"web.service": {Type: "simple"}}
	r := e.run(Options{})
	if r.Outcome != Blocked || !strings.Contains(r.Reason, "web.service") {
		t.Fatalf("got %+v", r)
	}
	if got := e.calls("startwait "); len(got) != 0 {
		t.Fatalf("started: %v", got)
	}
}

func TestOutsideWindowBlocks(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook)
	e.hook("d.hook", drainHook)
	e.clock.T = at(5, 0)
	want(t, e.run(Options{}), Blocked, "outside the maintenance window")
	if got := e.calls("run " + drainUnit); len(got) != 0 {
		t.Fatalf("drain ran: %v", got)
	}
}

func TestTempFailOutsideWindowBlocks(t *testing.T) {
	e := newEnv(t)
	e.clock.T = at(5, 0)
	e.sys.InhibitorsList = []sysd.Inhibitor{{What: "shutdown", Who: "backup", Why: "copying", Mode: "block"}}
	want(t, e.run(Options{}), Blocked, "outside the maintenance window")
	if len(e.clock.Sleeps) != 0 {
		t.Fatalf("slept %v", e.clock.Sleeps)
	}
}

func TestCutoffBlocks(t *testing.T) {
	e := newEnv(t)
	e.clock.T = at(3, 40)
	r := e.run(Options{})
	if r.Outcome != Blocked || !strings.Contains(r.Reason, "cutoff") {
		t.Fatalf("got %+v", r)
	}
}

func TestIgnoreWindow(t *testing.T) {
	e := newEnv(t)
	e.clock.T = at(12, 0)
	want(t, e.run(Options{IgnoreWindow: true}), Rebooting, "rebooting now")
}

func TestIgnoreWindowTempFailNoRetry(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook)
	e.exitCodes(75, 0)
	want(t, e.run(Options{IgnoreWindow: true}), Blocked, "temporary failure: precondition x.hook exited 75")
	if len(e.clock.Sleeps) != 0 {
		t.Fatalf("slept %v", e.clock.Sleeps)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook)
	e.hook("d.hook", drainHook+"Description=Drain this Elasticsearch node\n")
	e.hook("s.hook", "[Hook]\nPhase=stop\nUnit=pg.service\nDescription=Stop PostgreSQL\n")
	e.hook("y.hook", drainHook+"ConditionPathExists=!/run/reboot-required\n")
	e.sys.Wants = map[string][]string{"reboot-orchestrator-precondition.target": {"db-ok.service"}}
	e.sys.Units = map[string]sysd.UnitInfo{"db-ok.service": {Type: "oneshot", After: []string{"x.hook"}, Description: "Database is in sync"}}
	r := e.run(Options{DryRun: true})
	if r.Outcome != Rebooting {
		t.Fatalf("got %+v", r)
	}
	wantOut := "precondition:\n  x.hook\n  db-ok.service (target) — Database is in sync\n" +
		"drain:\n  d.hook — Drain this Elasticsearch node\n  skipped: y.hook (ConditionPathExists=!/run/reboot-required)\n" +
		"stop:\n  s.hook — Stop PostgreSQL\n" +
		"health:\n" +
		"would reboot\n"
	if e.out.String() != wantOut {
		t.Fatalf("output:\n%s\nwant:\n%s", e.out.String(), wantOut)
	}
	if e.metric("reboot_orchestrator_last_run_timestamp_seconds") != "" {
		t.Fatal("metrics written")
	}
	if _, err := os.Stat(e.p.Abs(e.p.StateDir())); !os.IsNotExist(err) {
		t.Fatalf("state dir exists: %v", err)
	}
	if got := e.calls("run " + drainUnit); len(got) != 0 {
		t.Fatalf("drain ran: %v", got)
	}
	if len(e.calls("run "+preUnit)) != 1 || len(e.calls("startwait db-ok.service")) != 1 {
		t.Fatalf("preconditions not run: %v", e.sys.CallLog())
	}
}

func TestDryRunWouldNotReboot(t *testing.T) {
	e := newEnv(t)
	e.clock.T = at(5, 0)
	r := e.run(Options{DryRun: true})
	if r.Outcome != Blocked || !strings.HasSuffix(e.out.String(), "would not reboot: blocked: outside the maintenance window\n") {
		t.Fatalf("got %+v, output %q", r, e.out.String())
	}
}

func TestConcurrentRunBlocked(t *testing.T) {
	e := newEnv(t)
	metricsPath := filepath.Join(e.p.Abs(textfileDir), runMetricsFile)
	if err := os.WriteFile(metricsPath, []byte("previous\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unlock, err := host.LockRun(e.p)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	want(t, e.run(Options{}), Blocked, "another run in progress")
	if b, _ := os.ReadFile(metricsPath); string(b) != "previous\n" {
		t.Fatalf("metrics changed: %q", b)
	}
	if len(e.sys.CallLog()) != 0 {
		t.Fatalf("calls %v", e.sys.CallLog())
	}
}

func TestMetricsWrittenOnBlocked(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook)
	e.exitCodes(3)
	if err := e.store().SetConsecutiveUnsuccessful(1); err != nil {
		t.Fatal(err)
	}
	e.run(Options{})
	if got := e.metric("reboot_orchestrator_last_outcome"); got != `reboot_orchestrator_last_outcome{outcome="blocked",reason="precondition x.hook exited 3"} 1` {
		t.Fatalf("last_outcome %q", got)
	}
	if e.counter() != 2 {
		t.Fatalf("counter %d", e.counter())
	}
	got := strings.Fields(e.metric("reboot_orchestrator_last_run_timestamp_seconds"))
	if len(got) != 2 {
		t.Fatalf("last_run %q", got)
	}
	if v, err := strconv.ParseFloat(got[1], 64); err != nil || int64(v) != at(1, 30).Unix() {
		t.Fatalf("last_run %q", got)
	}
	for _, m := range []string{"reboot_orchestrator_announced_timestamp_seconds 0", "reboot_orchestrator_last_reboot_timestamp_seconds 0", "reboot_orchestrator_consecutive_unsuccessful_runs 2"} {
		if e.metric(strings.Fields(m)[0]) != m {
			t.Fatalf("missing %q", m)
		}
	}
}

func TestWindowClosedKeepsCounter(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook)
	e.sys.OnRun = func(sysd.ExecSpec) (sysd.ExecResult, error) { return sysd.ExecResult{ExitCode: 75}, nil }
	if err := e.store().SetConsecutiveUnsuccessful(4); err != nil {
		t.Fatal(err)
	}
	if r := e.run(Options{}); r.Outcome != WindowClosed {
		t.Fatalf("got %+v", r)
	}
	if e.counter() != 4 {
		t.Fatalf("counter %d", e.counter())
	}
}

func TestTargetMemberFailedStateBlocks(t *testing.T) {
	e := newEnv(t)
	e.sys.Wants = map[string][]string{"reboot-orchestrator-precondition.target": {"db-ok.service"}}
	e.sys.Units = map[string]sysd.UnitInfo{"db-ok.service": {Type: "oneshot"}}
	e.sys.StartState = map[string]string{"db-ok.service": "failed"}
	want(t, e.run(Options{}), Blocked, "precondition db-ok.service failed with result exit-code")
	if got := e.calls("resetfailed db-ok.service"); len(got) != 1 {
		t.Fatalf("calls %v", e.sys.CallLog())
	}
}

func TestTargetMemberRemainAfterExitBlocks(t *testing.T) {
	e := newEnv(t)
	e.sys.Wants = map[string][]string{"reboot-orchestrator-health.target": {"up.service"}}
	e.sys.Units = map[string]sysd.UnitInfo{"up.service": {Type: "oneshot", RemainAfterExit: true}}
	r := e.run(Options{})
	if r.Outcome != Blocked || !strings.Contains(r.Reason, "up.service") || !strings.Contains(r.Reason, "RemainAfterExit") {
		t.Fatalf("got %+v", r)
	}
}

// overrunSys never finishes a start job before the context ends.
type overrunSys struct{ *fake.Systemd }

func (s overrunSys) StartUnitWait(ctx context.Context, name string) (sysd.UnitInfo, error) {
	<-ctx.Done()
	return sysd.UnitInfo{}, ctx.Err()
}

func TestTargetMemberOverrun(t *testing.T) {
	e := newEnv(t)
	e.config("[Reboot]\nMaintenanceWindow=01:00 3h\n[Timeouts]\nPreconditionSec=50ms\n")
	e.sys.Wants = map[string][]string{"reboot-orchestrator-precondition.target": {"slow.service"}}
	e.sys.Units = map[string]sysd.UnitInfo{"slow.service": {Type: "oneshot"}}
	e.wrap = overrunSys{e.sys}
	want(t, e.run(Options{}), Blocked, "precondition slow.service killed after 0.05s")
	if len(e.calls("stop slow.service")) != 1 || len(e.calls("resetfailed slow.service")) != 1 {
		t.Fatalf("calls %v", e.sys.CallLog())
	}
}

func TestPreconditionTimeoutFractional(t *testing.T) {
	e := newEnv(t)
	e.hook("x.hook", preHook+"TimeoutSec=1500ms\n")
	e.sys.Results = map[string][]sysd.ExecResult{preUnit: {{TimedOut: true}}}
	want(t, e.run(Options{}), Blocked, "precondition x.hook killed after 1.5s")
}

func TestSentinelCommandFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		res  sysd.ExecResult
		err  error
		want string
	}{
		"error":   {err: errors.New("dbus gone"), want: "reboot sentinel: sentinel command: dbus gone"},
		"timeout": {res: sysd.ExecResult{TimedOut: true}, want: "reboot sentinel: sentinel command: killed after 300s"},
		"exit 2":  {res: sysd.ExecResult{ExitCode: 2}, want: "reboot sentinel: sentinel command exited 2"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.config("[Reboot]\nMaintenanceWindow=01:00 3h\n[RebootSentinel]\nPath=\nCommand=/usr/bin/needs-reboot\n")
			var unit string
			e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
				unit = s.Unit
				return tc.res, tc.err
			}
			want(t, e.run(Options{}), Failed, tc.want)
			if unit != "reboot-orchestrator-sentinel.service" {
				t.Fatalf("unit %q", unit)
			}
		})
	}
}

func TestNotRequiredUpdateFailureKeepsCounter(t *testing.T) {
	e := newEnv(t)
	os.Remove(e.p.Abs("/run/reboot-required"))
	if err := e.store().SetConsecutiveUnsuccessful(2); err != nil {
		t.Fatal(err)
	}
	// A non-empty directory where the file is makes clearing it fail.
	e.write(e.p.StateDir()+"/required_since/x", "")
	r := e.run(Options{})
	if r.Outcome != Failed {
		t.Fatalf("got %+v", r)
	}
	if e.counter() != 2 {
		t.Fatalf("counter %d", e.counter())
	}
}

func TestDryRunLockHeldPrints(t *testing.T) {
	e := newEnv(t)
	unlock, err := host.LockRun(e.p)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	e.run(Options{DryRun: true})
	if got := e.out.String(); got != "would not reboot: blocked: another run in progress\n" {
		t.Fatalf("output %q", got)
	}
}

func TestZeroRetryIntervalFails(t *testing.T) {
	e := newEnv(t)
	e.config("[Reboot]\nMaintenanceWindow=01:00 3h\nRetryIntervalSec=0\n")
	r := e.run(Options{})
	if r.Outcome != Failed || !strings.Contains(r.Reason, "RetryIntervalSec") {
		t.Fatalf("got %+v", r)
	}
}

func TestReasonFileGroup(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	g, err := user.LookupGroupId(me.Gid)
	if err != nil {
		t.Skip(err)
	}
	e := newEnv(t)
	e.hook("x.hook", preHook+"User="+me.Username+"\nGroup="+g.Name+"\n")
	if r := e.run(Options{}); r.Outcome != Rebooting {
		t.Fatalf("got %+v", r)
	}

	e = newEnv(t)
	e.hook("x.hook", preHook+"User="+me.Username+"\nGroup=no-such-group-xyz\n")
	r := e.run(Options{})
	if r.Outcome != Blocked || !strings.Contains(r.Reason, "Group=no-such-group-xyz") {
		t.Fatalf("got %+v", r)
	}
	if len(e.calls("run ")) != 0 {
		t.Fatalf("hook ran: %v", e.sys.CallLog())
	}
}

func TestTargetMemberUser(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	for _, name := range []string{me.Username, "no-such-user-xyz"} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.sys.Wants = map[string][]string{"reboot-orchestrator-precondition.target": {"db-ok.service"}}
			e.sys.Units = map[string]sysd.UnitInfo{"db-ok.service": {Type: "oneshot", ExecMainStatus: 1, User: name}}
			want(t, e.run(Options{}), Blocked, "precondition db-ok.service exited 1")
			if got := e.calls("startwait db-ok.service"); len(got) != 1 {
				t.Fatalf("calls %v", e.sys.CallLog())
			}
			if _, err := os.Stat(e.p.Abs("/run/reboot-orchestrator/reason/db-ok.service")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDryRunMarksPreconditionEnvironment(t *testing.T) {
	for _, dry := range []bool{false, true} {
		e := newEnv(t)
		e.hook("x.hook", preHook)
		var env []string
		e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
			if s.Unit == preUnit {
				env = s.Env
			}
			return sysd.ExecResult{}, nil
		}
		e.run(Options{DryRun: dry})
		if got := slices.Contains(env, "REBOOT_ORCHESTRATOR_DRY_RUN=1"); got != dry {
			t.Fatalf("dry run %v: env %v", dry, env)
		}
	}
}
