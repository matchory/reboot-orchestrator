package runner

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/fleetlock"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
	"github.com/matchory/reboot-orchestrator/internal/sysd/fake"
)

const stopHook = "[Hook]\nPhase=stop\nUnit=pg.service\n"

var restoreUnit = hook.TransientUnitName(hook.Drain, "restore", "d.hook")

// actions returns the calls that change the host, in order.
func (e *env) actions() []string {
	var out []string
	for _, c := range e.sys.CallLog() {
		for _, p := range []string{"run ", "stopbatch ", "start ", "reboot"} {
			if strings.HasPrefix(c, p) {
				out = append(out, c)
			}
		}
	}
	return out
}

func wantActions(t *testing.T, e *env, want ...string) {
	t.Helper()
	if got := e.actions(); !slices.Equal(got, want) {
		t.Fatalf("actions\n%q\nwant\n%q", got, want)
	}
}

func (e *env) drainHooks() []string {
	e.t.Helper()
	names, err := e.store().PendingRestores()
	if err != nil {
		e.t.Fatal(err)
	}
	return names
}

type fakeLock struct {
	mu    sync.Mutex
	pre   []error
	calls []string
}

func (l *fakeLock) PreReboot(context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, "pre-reboot")
	if len(l.pre) == 0 {
		return nil
	}
	err := l.pre[0]
	l.pre = l.pre[1:]
	return err
}

func (l *fakeLock) SteadyState(context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, "steady-state")
	return nil
}

// hookedSys runs callbacks before StopBatch and Reboot.
type hookedSys struct {
	*fake.Systemd
	beforeStop, beforeReboot func()
}

func (s hookedSys) StopBatch(ctx context.Context, units []string) ([]string, error) {
	if s.beforeStop != nil {
		s.beforeStop()
	}
	return s.Systemd.StopBatch(ctx, units)
}

func (s hookedSys) Reboot(ctx context.Context) error {
	if s.beforeReboot != nil {
		s.beforeReboot()
	}
	return s.Systemd.Reboot(ctx)
}

func TestHappyPathReboots(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	e.hook("s.hook", stopHook)
	want(t, e.run(Options{}), Rebooting, "rebooting now")
	wantActions(t, e, "run "+drainUnit+" /usr/bin/drain", "stopbatch pg.service", "reboot")
	st := e.store()
	if v, err := st.LastReboot(); err != nil || v != at(1, 30).Add(40*time.Second).Unix() {
		t.Fatalf("last reboot %d %v", v, err)
	}
	if v, err := st.BootID(); err != nil || v != bootID {
		t.Fatalf("boot id %q %v", v, err)
	}
	ds, err := st.Drains()
	if err != nil || len(ds) != 1 {
		t.Fatalf("drains %+v %v", ds, err)
	}
	r := ds[0].Restore
	wantEnv := []string{
		"REBOOT_ORCHESTRATOR_PHASE=drain",
		"REBOOT_ORCHESTRATOR_ACTION=restore",
		"REBOOT_ORCHESTRATOR_REASON_FILE=/run/reboot-orchestrator/reason/" + restoreUnit,
	}
	if ds[0].Hook != "d.hook" || r.Unit != restoreUnit || !slices.Equal(r.Argv, []string{"/usr/bin/restore"}) ||
		!slices.Equal(r.Env, wantEnv) || r.Timeout != 30*time.Minute || r.StateDirectory != "reboot-orchestrator/hooks/d.hook" {
		t.Fatalf("record %+v", ds[0])
	}
	if e.counter() != 0 {
		t.Fatalf("counter %d", e.counter())
	}
}

func TestDrainSpec(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook+"TimeoutSec=90s\nEnvironmentFile=/etc/default/d\n")
	var got sysd.ExecSpec
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		if s.Unit == drainUnit {
			got = s
		}
		return sysd.ExecResult{}, nil
	}
	e.run(Options{})
	wantEnv := []string{
		"REBOOT_ORCHESTRATOR_PHASE=drain",
		"REBOOT_ORCHESTRATOR_ACTION=start",
		"REBOOT_ORCHESTRATOR_REASON_FILE=/run/reboot-orchestrator/reason/" + drainUnit,
	}
	if !slices.Equal(got.Argv, []string{"/usr/bin/drain"}) || !slices.Equal(got.Env, wantEnv) ||
		got.Timeout != 90*time.Second || got.EnvironmentFile != "/etc/default/d" ||
		got.StateDirectory != "reboot-orchestrator/hooks/d.hook" {
		t.Fatalf("spec %+v", got)
	}
	ds, _ := e.store().Drains()
	if len(ds) != 1 || ds[0].Restore.Timeout != 90*time.Second || ds[0].Restore.EnvironmentFile != "/etc/default/d" {
		t.Fatalf("record %+v", ds)
	}
}

func TestAnnounceBeforeStop(t *testing.T) {
	e := newEnv(t)
	e.hook("s.hook", stopHook)
	e.clock.onSleep = func(int) {
		if got := e.metric("reboot_orchestrator_last_outcome"); got != `reboot_orchestrator_last_outcome{outcome="announced",reason="gates passed"} 1` {
			t.Errorf("during delay: %q", got)
		}
		if len(e.calls("stopbatch")) != 0 {
			t.Error("stopped before the delay")
		}
	}
	want(t, e.run(Options{}), Rebooting, "rebooting now")
	if !slices.Equal(e.clock.Sleeps, []time.Duration{40 * time.Second}) {
		t.Fatalf("sleeps %v", e.clock.Sleeps)
	}
	if v, err := e.store().Announced(); err != nil || v != at(1, 30).Unix() {
		t.Fatalf("announced %d %v", v, err)
	}
}

func TestDrainFailRestoresItself(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	e.hook("s.hook", stopHook)
	e.sys.Results = map[string][]sysd.ExecResult{drainUnit: {{ExitCode: 3}}}
	want(t, e.run(Options{}), Failed, "drain d.hook exited 3")
	wantActions(t, e, "run "+drainUnit+" /usr/bin/drain", "run "+restoreUnit+" /usr/bin/restore")
	if d := e.drainHooks(); len(d) != 0 {
		t.Fatalf("drain records %v", d)
	}
	if v, err := e.store().Announced(); err != nil || v != 0 {
		t.Fatalf("announced %d %v", v, err)
	}
}

func TestDrainTimeoutRestores(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	e.sys.Results = map[string][]sysd.ExecResult{drainUnit: {{TimedOut: true}}}
	want(t, e.run(Options{}), Failed, "drain d.hook killed after 1800s")
	wantActions(t, e, "run "+drainUnit+" /usr/bin/drain", "run "+restoreUnit+" /usr/bin/restore")
}

func TestFailedRestoreKeepsRecord(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	e.sys.Results = map[string][]sysd.ExecResult{drainUnit: {{ExitCode: 3}}, restoreUnit: {{ExitCode: 1}}}
	want(t, e.run(Options{}), Failed, "drain d.hook exited 3")
	if d := e.drainHooks(); !slices.Equal(d, []string{"d.hook"}) {
		t.Fatalf("drain records %v", d)
	}
}

func TestDrain75RestoresAndRetries(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	e.sys.Results = map[string][]sysd.ExecResult{drainUnit: {{ExitCode: 75}, {ExitCode: 0}}}
	want(t, e.run(Options{}), Rebooting, "rebooting now")
	wantActions(t, e,
		"run "+drainUnit+" /usr/bin/drain", "run "+restoreUnit+" /usr/bin/restore",
		"run "+drainUnit+" /usr/bin/drain", "reboot")
	if !slices.Equal(e.clock.Sleeps, []time.Duration{5 * time.Minute, 40 * time.Second}) {
		t.Fatalf("sleeps %v", e.clock.Sleeps)
	}
}

func TestTwoDrainsSecondFailsBothRestoredReverse(t *testing.T) {
	e := newEnv(t)
	e.hook("a.hook", "[Hook]\nPhase=drain\nExecStart=/usr/bin/drain-a\nExecRestore=/usr/bin/restore-a\n")
	e.hook("b.hook", "[Hook]\nPhase=drain\nAfter=a.hook\nExecStart=/usr/bin/drain-b\nExecRestore=/usr/bin/restore-b\n")
	unit := func(action, name string) string { return hook.TransientUnitName(hook.Drain, action, name) }
	e.sys.Results = map[string][]sysd.ExecResult{unit("start", "b.hook"): {{ExitCode: 1}}}
	want(t, e.run(Options{}), Failed, "drain b.hook exited 1")
	wantActions(t, e,
		"run "+unit("start", "a.hook")+" /usr/bin/drain-a",
		"run "+unit("start", "b.hook")+" /usr/bin/drain-b",
		"run "+unit("restore", "b.hook")+" /usr/bin/restore-b",
		"run "+unit("restore", "a.hook")+" /usr/bin/restore-a")
}

func TestStopFailStartsStoppedAndRestores(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	e.hook("s.hook", "[Hook]\nPhase=stop\nUnit=a.service\n")
	e.hook("t.hook", "[Hook]\nPhase=stop\nUnit=b.service\n")
	e.sys.StopBatchFails = true
	want(t, e.run(Options{}), Failed, "stop failed: fake: stop batch failed")
	wantActions(t, e,
		"run "+drainUnit+" /usr/bin/drain", "stopbatch a.service,b.service",
		"start a.service", "run "+restoreUnit+" /usr/bin/restore")
}

func TestRebootRefusedRestoresEverything(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	e.hook("s.hook", stopHook)
	st := e.store()
	if err := st.SetLastReboot(100); err != nil {
		t.Fatal(err)
	}
	if err := st.SetConsecutiveUnsuccessful(2); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBootID("previous-boot"); err != nil {
		t.Fatal(err)
	}
	e.sys.RebootErr = errors.New("access denied")
	want(t, e.run(Options{}), Failed, "reboot refused: access denied")
	wantActions(t, e,
		"run "+drainUnit+" /usr/bin/drain", "stopbatch pg.service", "reboot",
		"start pg.service", "run "+restoreUnit+" /usr/bin/restore")
	if v, err := st.LastReboot(); err != nil || v != 100 {
		t.Fatalf("last reboot %d %v", v, err)
	}
	if e.counter() != 3 {
		t.Fatalf("counter %d", e.counter())
	}
	if v, err := st.BootID(); err != nil || v != "previous-boot" {
		t.Fatalf("boot id %q %v", v, err)
	}
}

func TestRebootRefusedFirstEverClearsLastReboot(t *testing.T) {
	e := newEnv(t)
	e.sys.RebootErr = errors.New("access denied")
	want(t, e.run(Options{}), Failed, "reboot refused: access denied")
	if v, err := e.store().LastReboot(); err != nil || v != 0 {
		t.Fatalf("last reboot %d %v", v, err)
	}
	if v, err := e.store().BootID(); err != nil || v != "" {
		t.Fatalf("boot id %q %v", v, err)
	}
	if e.metric("reboot_orchestrator_last_reboot_timestamp_seconds") != "reboot_orchestrator_last_reboot_timestamp_seconds 0" {
		t.Fatalf("metric %q", e.metric("reboot_orchestrator_last_reboot_timestamp_seconds"))
	}
}

func TestMetricsWrittenBeforeReboot(t *testing.T) {
	e := newEnv(t)
	if err := e.store().SetConsecutiveUnsuccessful(2); err != nil {
		t.Fatal(err)
	}
	var outcome, counter, lastReboot string
	var stored int64
	now := at(1, 30).Add(40 * time.Second).Unix()
	e.wrap = hookedSys{Systemd: e.sys, beforeReboot: func() {
		outcome = e.metric("reboot_orchestrator_last_outcome")
		counter = e.metric("reboot_orchestrator_consecutive_unsuccessful_runs")
		lastReboot = e.metric("reboot_orchestrator_last_reboot_timestamp_seconds")
		stored, _ = e.store().LastReboot()
	}}
	e.run(Options{})
	if outcome != `reboot_orchestrator_last_outcome{outcome="rebooting",reason="rebooting now"} 1` ||
		counter != "reboot_orchestrator_consecutive_unsuccessful_runs 0" {
		t.Fatalf("at reboot: %q %q", outcome, counter)
	}
	if v, err := strconv.ParseFloat(strings.TrimPrefix(lastReboot, "reboot_orchestrator_last_reboot_timestamp_seconds "), 64); stored != now || err != nil || int64(v) != now {
		t.Fatalf("last reboot at reboot: %d %q", stored, lastReboot)
	}
}

func TestInhibitorAppearsBeforeReboot(t *testing.T) {
	e := newEnv(t)
	e.hook("s.hook", stopHook)
	e.wrap = hookedSys{Systemd: e.sys, beforeStop: func() {
		e.sys.Update(func(f *fake.Systemd) {
			f.InhibitorsList = []sysd.Inhibitor{{What: "shutdown", Who: "backup", Why: "copying", Mode: "block"}}
		})
	}}
	want(t, e.run(Options{}), Failed, "reboot refused: inhibitor backup: copying")
	wantActions(t, e, "stopbatch pg.service", "start pg.service")
}

func TestFleetLockBusyRetries(t *testing.T) {
	e := newEnv(t)
	fl := &fakeLock{pre: []error{&fleetlock.Error{Status: 500, Kind: "failed_lock"}, nil}}
	e.fleet = fl
	want(t, e.run(Options{}), Rebooting, "rebooting now")
	if !slices.Equal(fl.calls, []string{"pre-reboot", "steady-state", "pre-reboot"}) {
		t.Fatalf("lock calls %v", fl.calls)
	}
	if !strings.Contains(e.log.String(), `reason="fleet lock: failed_lock"`) {
		t.Fatalf("log %s", e.log.String())
	}
	if _, ok, err := e.store().LockHeld(); err != nil || !ok {
		t.Fatalf("lock not recorded: %v", err)
	}
}

func TestFleetLockWithoutKind(t *testing.T) {
	e := newEnv(t)
	e.fleet = &fakeLock{pre: []error{&fleetlock.Error{Status: 502}, nil}}
	want(t, e.run(Options{}), Rebooting, "rebooting now")
	if !strings.Contains(e.log.String(), `reason="fleet lock: HTTP 502"`) {
		t.Fatalf("log %s", e.log.String())
	}
}

func TestFleetLockReleasedOnDrainFail(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	fl := &fakeLock{}
	e.fleet = fl
	e.sys.Results = map[string][]sysd.ExecResult{drainUnit: {{ExitCode: 3}}}
	want(t, e.run(Options{}), Failed, "drain d.hook exited 3")
	if !slices.Equal(fl.calls, []string{"pre-reboot", "steady-state"}) {
		t.Fatalf("lock calls %v", fl.calls)
	}
	if _, ok, err := e.store().LockHeld(); err != nil || ok {
		t.Fatalf("lock record kept: %v", err)
	}
}

func TestStopSetIncludesTargetMembers(t *testing.T) {
	e := newEnv(t)
	e.hook("s.hook", stopHook)
	e.sys.Wants = map[string][]string{"reboot-orchestrator-stop.target": {"app.service"}}
	want(t, e.run(Options{}), Rebooting, "rebooting now")
	if got := e.calls("stopbatch"); !slices.Equal(got, []string{"stopbatch app.service,pg.service"}) {
		t.Fatalf("calls %v", e.sys.CallLog())
	}
}

func TestMissingBootIDFailsBeforeChanges(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	e.write(e.p.BootIDFile(), "")
	r := e.run(Options{})
	if r.Outcome != Failed || !strings.Contains(r.Reason, "boot id") {
		t.Fatalf("got %+v", r)
	}
	wantActions(t, e)
}

func TestFleetLockTransportErrorReason(t *testing.T) {
	e := newEnv(t)
	e.fleet = &fakeLock{pre: []error{&url.Error{Op: "Post", URL: "http://lock.internal:8080/v1/pre-reboot",
		Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}}}}
	want(t, e.run(Options{IgnoreWindow: true}), Blocked, "temporary failure: fleet lock: connection refused")
}

func TestRestorePendingBlocks(t *testing.T) {
	e := newEnv(t)
	e.hook("a.hook", drainHook)
	for i, n := range []string{"a.hook", "b.hook"} {
		if err := e.store().AddDrain(state.DrainRecord{Hook: n, Seq: i}); err != nil {
			t.Fatal(err)
		}
	}
	fl := &fakeLock{}
	e.fleet = fl
	want(t, e.run(Options{}), Blocked, "restore pending: a.hook, b.hook")
	wantActions(t, e)
	if len(fl.calls) != 0 {
		t.Fatalf("lock calls %v", fl.calls)
	}
	e.run(Options{DryRun: true})
	if !strings.HasSuffix(e.out.String(), "would not reboot: blocked: restore pending: a.hook, b.hook\n") {
		t.Fatalf("output %q", e.out.String())
	}
}

func TestLockHeldFromPreviousRebootBlocks(t *testing.T) {
	e := newEnv(t)
	if err := e.store().SetLockHeld(100); err != nil {
		t.Fatal(err)
	}
	fl := &fakeLock{}
	e.fleet = fl
	want(t, e.run(Options{}), Blocked, "fleet lock still held from the previous reboot (health check not passed; release-lock to override)")
	if len(fl.calls) != 0 || len(e.calls("reboot")) != 0 {
		t.Fatalf("lock calls %v, calls %v", fl.calls, e.sys.CallLog())
	}
}

func TestUnreadablePendingStateFails(t *testing.T) {
	e := newEnv(t)
	e.write(e.p.StateDir()+"/lock_held", "garbage\n")
	r := e.run(Options{})
	if r.Outcome != Failed || !strings.Contains(r.Reason, "fleet lock") {
		t.Fatalf("got %+v", r)
	}
	wantActions(t, e)
}

func TestCancelBeforeRebootRestores(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	e.hook("s.hook", stopHook)
	fl := &fakeLock{}
	e.fleet = fl
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancelled while draining, so the pre-reboot delay is interrupted.
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		if s.Unit == drainUnit {
			cancel()
		}
		return sysd.ExecResult{}, nil
	}
	want(t, e.runner().Run(ctx, Options{Out: &e.out}), Failed, "interrupted: context canceled")
	wantActions(t, e, "run "+drainUnit+" /usr/bin/drain", "run "+restoreUnit+" /usr/bin/restore")
	if !slices.Equal(fl.calls, []string{"pre-reboot", "steady-state"}) {
		t.Fatalf("lock calls %v", fl.calls)
	}
	if d := e.drainHooks(); len(d) != 0 {
		t.Fatalf("drain records %v", d)
	}
}

func TestFailedRestoreKeepsFleetLock(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	fl := &fakeLock{}
	e.fleet = fl
	e.sys.Results = map[string][]sysd.ExecResult{drainUnit: {{ExitCode: 3}}, restoreUnit: {{ExitCode: 1}}}
	want(t, e.run(Options{}), Failed, "drain d.hook exited 3")
	if !slices.Equal(fl.calls, []string{"pre-reboot"}) {
		t.Fatalf("lock calls %v", fl.calls)
	}
	if _, ok, err := e.store().LockHeld(); err != nil || !ok {
		t.Fatalf("lock record cleared: %v", err)
	}
	if d := e.drainHooks(); !slices.Equal(d, []string{"d.hook"}) {
		t.Fatalf("drain records %v", d)
	}
	if !strings.Contains(e.log.String(), "keeping the fleet lock") {
		t.Fatalf("log %s", e.log.String())
	}
}

func TestUnitNotRestartedKeepsFleetLock(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*env)
	}{
		{"stop failed", func(e *env) { e.sys.StopBatchFails = true }},
		{"reboot refused", func(e *env) { e.sys.RebootErr = errors.New("access denied") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.hook("d.hook", drainHook)
			e.hook("s.hook", stopHook)
			fl := &fakeLock{}
			e.fleet = fl
			e.sys.StartState = map[string]string{"pg.service": "failed"}
			tc.setup(e)
			if r := e.run(Options{}); r.Outcome != Failed {
				t.Fatalf("got %+v", r)
			}
			if len(e.calls("start pg.service")) != 1 || len(e.calls("run "+restoreUnit)) != 1 {
				t.Fatalf("calls %v", e.sys.CallLog())
			}
			if !slices.Equal(fl.calls, []string{"pre-reboot"}) {
				t.Fatalf("lock calls %v", fl.calls)
			}
			if _, ok, err := e.store().LockHeld(); err != nil || !ok {
				t.Fatalf("lock record cleared: %v", err)
			}
			if !strings.Contains(e.log.String(), "pg.service") {
				t.Fatalf("log %s", e.log.String())
			}
		})
	}
}

func TestUnitsRestartedReleasesFleetLock(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	e.hook("s.hook", stopHook)
	fl := &fakeLock{}
	e.fleet = fl
	e.sys.RebootErr = errors.New("access denied")
	want(t, e.run(Options{}), Failed, "reboot refused: access denied")
	if !slices.Equal(fl.calls, []string{"pre-reboot", "steady-state"}) {
		t.Fatalf("lock calls %v", fl.calls)
	}
	if _, ok, err := e.store().LockHeld(); err != nil || ok {
		t.Fatalf("lock record kept: %v", err)
	}
}

func TestDrainUnknownUserLeavesNoRecord(t *testing.T) {
	e := newEnv(t)
	e.hook("a.hook", "[Hook]\nPhase=drain\nExecStart=/usr/bin/drain-a\nExecRestore=/usr/bin/restore-a\n")
	e.hook("b.hook", "[Hook]\nPhase=drain\nAfter=a.hook\nExecStart=/usr/bin/drain-b\nExecRestore=/usr/bin/restore-b\nUser=no-such-user-xyz\n")
	fl := &fakeLock{}
	e.fleet = fl
	r := e.run(Options{})
	if r.Outcome != Failed || !strings.Contains(r.Reason, "drain b.hook") || !strings.Contains(r.Reason, "User=no-such-user-xyz") {
		t.Fatalf("got %+v", r)
	}
	unit := func(action, name string) string { return hook.TransientUnitName(hook.Drain, action, name) }
	wantActions(t, e, "run "+unit("start", "a.hook")+" /usr/bin/drain-a", "run "+unit("restore", "a.hook")+" /usr/bin/restore-a")
	if d := e.drainHooks(); len(d) != 0 {
		t.Fatalf("drain records %v", d)
	}
	if !slices.Equal(fl.calls, []string{"pre-reboot", "steady-state"}) {
		t.Fatalf("lock calls %v", fl.calls)
	}
}

// hangingStart is a systemd whose start jobs never finish.
type hangingStart struct{ *fake.Systemd }

var errUnbounded = errors.New("restart wait not bounded")

func (s hangingStart) StartUnits(ctx context.Context, units []string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(10 * time.Second):
		return errUnbounded
	}
}

func TestRestartWaitBoundedByDrainTimeout(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*env)
	}{
		{"stop failed", func(e *env) { e.sys.StopBatchFails = true }},
		{"reboot refused", func(e *env) { e.sys.RebootErr = errors.New("access denied") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.config("[Reboot]\nMaintenanceWindow=01:00 3h\n[Timeouts]\nDrainSec=100ms\n")
			e.hook("d.hook", drainHook)
			e.hook("s.hook", stopHook)
			fl := &fakeLock{}
			e.fleet = fl
			e.wrap = hangingStart{e.sys}
			tc.setup(e)
			if r := e.run(Options{}); r.Outcome != Failed {
				t.Fatalf("got %+v", r)
			}
			if strings.Contains(e.log.String(), errUnbounded.Error()) {
				t.Fatalf("log %s", e.log.String())
			}
			if len(e.calls("run "+restoreUnit)) != 1 {
				t.Fatalf("restore did not run: %q", e.sys.CallLog())
			}
			if !slices.Equal(fl.calls, []string{"pre-reboot"}) {
				t.Fatalf("lock calls %v", fl.calls)
			}
			if _, ok, err := e.store().LockHeld(); err != nil || !ok {
				t.Fatalf("lock record cleared: %v", err)
			}
			if !strings.Contains(e.log.String(), "deadline exceeded") {
				t.Fatalf("log %s", e.log.String())
			}
		})
	}
}

func TestRebootErrorWhileShuttingDown(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setup   func(*fake.Systemd)
		outcome Outcome
		reason  []string
	}{
		{"shutting down", func(f *fake.Systemd) { f.ShutdownPending = true }, Rebooting,
			[]string{"rebooting (reboot call returned: connection reset)"}},
		{"shutdown state unknown", func(f *fake.Systemd) { f.ShuttingDownErr = errors.New("bus gone") }, Failed,
			[]string{"connection reset", "bus gone"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.hook("d.hook", drainHook)
			e.hook("s.hook", stopHook)
			fl := &fakeLock{}
			e.fleet = fl
			e.sys.RebootErr = errors.New("connection reset")
			tc.setup(e.sys)
			r := e.run(Options{})
			if r.Outcome != tc.outcome {
				t.Fatalf("got %+v", r)
			}
			for _, s := range tc.reason {
				if !strings.Contains(r.Reason, s) {
					t.Fatalf("reason %q lacks %q", r.Reason, s)
				}
			}
			if len(e.calls("shuttingdown")) != 1 {
				t.Fatalf("calls %q", e.sys.CallLog())
			}
			wantActions(t, e, "run "+drainUnit+" /usr/bin/drain", "stopbatch pg.service", "reboot")
			if !slices.Equal(fl.calls, []string{"pre-reboot"}) {
				t.Fatalf("lock calls %v", fl.calls)
			}
			if _, ok, err := e.store().LockHeld(); err != nil || !ok {
				t.Fatalf("lock record cleared: %v", err)
			}
			if d := e.drainHooks(); !slices.Equal(d, []string{"d.hook"}) {
				t.Fatalf("drain records %v", d)
			}
			if v, err := e.store().BootID(); err != nil || v != bootID {
				t.Fatalf("boot id %q %v", v, err)
			}
			if v, err := e.store().LastReboot(); err != nil || v == 0 {
				t.Fatalf("last reboot %d %v", v, err)
			}
		})
	}
}

func TestRebootRefusedChecksShutdownState(t *testing.T) {
	e := newEnv(t)
	e.sys.RebootErr = errors.New("access denied")
	want(t, e.run(Options{}), Failed, "reboot refused: access denied")
	if len(e.calls("shuttingdown")) != 1 {
		t.Fatalf("calls %q", e.sys.CallLog())
	}
}

// hangingShutdownState is a systemd whose shutdown state never answers.
type hangingShutdownState struct{ *fake.Systemd }

func (s hangingShutdownState) ShuttingDown(ctx context.Context) (bool, error) {
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-time.After(10 * time.Second):
		return false, errUnbounded
	}
}

func TestShutdownStateReadIsBounded(t *testing.T) {
	defer func(d time.Duration) { shutdownStateTimeout = d }(shutdownStateTimeout)
	shutdownStateTimeout = 100 * time.Millisecond
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	e.hook("s.hook", stopHook)
	fl := &fakeLock{}
	e.fleet = fl
	e.sys.RebootErr = errors.New("connection reset")
	e.wrap = hangingShutdownState{e.sys}
	r := e.run(Options{})
	if r.Outcome != Failed || !strings.Contains(r.Reason, "connection reset") || !strings.Contains(r.Reason, "deadline exceeded") {
		t.Fatalf("got %+v", r)
	}
	wantActions(t, e, "run "+drainUnit+" /usr/bin/drain", "stopbatch pg.service", "reboot")
	if !slices.Equal(fl.calls, []string{"pre-reboot"}) {
		t.Fatalf("lock calls %v", fl.calls)
	}
	if d := e.drainHooks(); !slices.Equal(d, []string{"d.hook"}) {
		t.Fatalf("drain records %v", d)
	}
}

func TestRestoreContextAborted(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	var env []string
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		if s.Unit == restoreUnit {
			env = s.Env
		}
		if s.Unit == drainUnit {
			return sysd.ExecResult{ExitCode: 3}, nil
		}
		return sysd.ExecResult{}, nil
	}
	want(t, e.run(Options{}), Failed, "drain d.hook exited 3")
	if !slices.Contains(env, "REBOOT_ORCHESTRATOR_RESTORE=aborted") {
		t.Fatalf("restore env %v", env)
	}
}

func TestDrainRecordKeepsBootID(t *testing.T) {
	e := newEnv(t)
	e.hook("d.hook", drainHook)
	e.hook("s.hook", stopHook)
	want(t, e.run(Options{}), Rebooting, "rebooting now")
	ds, err := e.store().Drains()
	if err != nil || len(ds) != 1 || ds[0].BootID != bootID {
		t.Fatalf("drains %+v %v", ds, err)
	}
}
