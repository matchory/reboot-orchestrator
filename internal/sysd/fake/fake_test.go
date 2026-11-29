package fake_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/matchory/reboot-orchestrator/internal/sysd"
	"github.com/matchory/reboot-orchestrator/internal/sysd/fake"
)

var _ sysd.Systemd = (*fake.Systemd)(nil)

func TestFakeRecordsCalls(t *testing.T) {
	ctx := context.Background()
	f := &fake.Systemd{}
	if _, err := f.RunTransient(ctx, sysd.ExecSpec{Unit: "hook-a", Argv: []string{"/bin/true", "x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.StopBatch(ctx, []string{"b", "a"}); err != nil {
		t.Fatal(err)
	}
	if err := f.StartUnits(ctx, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if err := f.Reboot(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"run hook-a /bin/true", "stopbatch a,b", "start a", "start b", "reboot"}
	if got := f.CallLog(); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}

func TestRunTransientScripted(t *testing.T) {
	ctx := context.Background()
	f := &fake.Systemd{Results: map[string][]sysd.ExecResult{
		"u": {{ExitCode: 3}, {TimedOut: true}},
	}}
	spec := sysd.ExecSpec{Unit: "u", Argv: []string{"x"}}
	for i, want := range []sysd.ExecResult{{ExitCode: 3}, {TimedOut: true}, {}} {
		got, err := f.RunTransient(ctx, spec)
		if err != nil || got != want {
			t.Fatalf("run %d = %+v, %v; want %+v", i, got, err, want)
		}
	}
	boom := errors.New("boom")
	f.OnRun = func(sysd.ExecSpec) (sysd.ExecResult, error) { return sysd.ExecResult{ExitCode: 9}, boom }
	if got, err := f.RunTransient(ctx, spec); got.ExitCode != 9 || err != boom {
		t.Fatalf("OnRun not used: %+v, %v", got, err)
	}
}

func TestStopBatch(t *testing.T) {
	ctx := context.Background()
	f := &fake.Systemd{Units: map[string]sysd.UnitInfo{
		"down": {Name: "down", ActiveState: "inactive"},
		"up":   {Name: "up", ActiveState: "active"},
	}}
	stopped, err := f.StopBatch(ctx, []string{"up", "down", "unknown"})
	if err != nil || !reflect.DeepEqual(stopped, []string{"unknown", "up"}) {
		t.Fatalf("stopped = %v, %v", stopped, err)
	}
	if st := f.Units["up"].ActiveState; st != "inactive" {
		t.Fatalf("up state = %q after stop", st)
	}

	f = &fake.Systemd{StopBatchFails: true}
	stopped, err = f.StopBatch(ctx, []string{"b", "a"})
	if err == nil || !reflect.DeepEqual(stopped, []string{"a"}) {
		t.Fatalf("failing stopbatch = %v, %v", stopped, err)
	}
	if st := f.Units["a"].ActiveState; st != "inactive" {
		t.Fatalf("returned unit state = %q, want inactive", st)
	}
}

func TestStateAccessors(t *testing.T) {
	ctx := context.Background()
	f := &fake.Systemd{
		Wants:          map[string][]string{"t": {"a"}},
		Failed:         []string{"f"},
		Synced:         true,
		TimerOn:        true,
		Active:         []string{"x"},
		InhibitorsList: []sysd.Inhibitor{{What: "shutdown", Mode: "block"}},
		RebootErr:      errors.New("no"),
	}
	if w, _ := f.TargetWants(ctx, "t"); !reflect.DeepEqual(w, []string{"a"}) {
		t.Fatalf("wants = %v", w)
	}
	if v, _ := f.FailedServices(ctx); !reflect.DeepEqual(v, []string{"f"}) {
		t.Fatalf("failed = %v", v)
	}
	if ok, _ := f.NTPSynchronized(ctx); !ok {
		t.Fatal("synced")
	}
	if ok, _ := f.TimerEnabledActive(ctx, "t.timer"); !ok {
		t.Fatal("timer")
	}
	if v, _ := f.ActiveUnits(ctx, []string{"*"}); !reflect.DeepEqual(v, []string{"x"}) {
		t.Fatalf("active = %v", v)
	}
	if v, _ := f.Inhibitors(ctx); len(v) != 1 {
		t.Fatalf("inhibitors = %v", v)
	}
	if err := f.Reboot(ctx); err == nil {
		t.Fatal("RebootErr not returned")
	}
	if v, err := f.ShuttingDown(ctx); v || err != nil {
		t.Fatalf("shutting down = %v, %v", v, err)
	}
	f.Update(func(f *fake.Systemd) { f.ShutdownPending = true })
	if v, err := f.ShuttingDown(ctx); !v || err != nil {
		t.Fatalf("shutting down = %v, %v", v, err)
	}
	f.Update(func(f *fake.Systemd) { f.ShuttingDownErr = errors.New("gone") })
	if _, err := f.ShuttingDown(ctx); err == nil {
		t.Fatal("ShuttingDownErr not returned")
	}
	f.Update(func(f *fake.Systemd) { f.RebootErr = nil; f.InhibitorsList = nil })
	if err := f.Reboot(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.Inhibitors(ctx); len(v) != 0 {
		t.Fatalf("inhibitors after Update = %v", v)
	}
}

func TestUnitLifecycle(t *testing.T) {
	ctx := context.Background()
	f := &fake.Systemd{
		Units:      map[string]sysd.UnitInfo{"bad": {ActiveState: "failed", Result: "exit-code"}},
		StartState: map[string]string{"bad": "failed"},
	}
	if u, _ := f.Unit(ctx, "none"); u.Name != "none" || u.ActiveState != "active" {
		t.Fatalf("unknown unit = %+v", u)
	}
	if u, _ := f.StartUnitWait(ctx, "svc"); u.Name != "svc" || u.ActiveState != "active" {
		t.Fatalf("start = %+v", u)
	}
	if u, _ := f.StartUnitWait(ctx, "bad"); u.ActiveState != "failed" || u.Name != "bad" {
		t.Fatalf("scripted start = %+v", u)
	}
	_ = f.StopUnit(ctx, "svc")
	if u, _ := f.Unit(ctx, "svc"); u.ActiveState != "inactive" {
		t.Fatalf("after stop = %+v", u)
	}
	_ = f.ResetFailed(ctx, "bad")
	want := []string{"unit none", "startwait svc", "startwait bad", "stop svc", "unit svc", "resetfailed bad"}
	if got := f.CallLog(); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}

func TestConcurrentUse(t *testing.T) {
	ctx := context.Background()
	f := &fake.Systemd{}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			_, _ = f.StopBatch(ctx, []string{"a"})
			f.Update(func(f *fake.Systemd) { f.Synced = !f.Synced })
			_ = f.CallLog()
		})
	}
	wg.Wait()
	if n := len(f.CallLog()); n != 20 {
		t.Fatalf("calls = %d", n)
	}
}

func TestStartAfterStopIsActive(t *testing.T) {
	ctx := context.Background()
	f := &fake.Systemd{StartState: map[string]string{"bad": "failed"}}
	_ = f.StopUnit(ctx, "svc")
	if u, _ := f.StartUnitWait(ctx, "svc"); u.ActiveState != "active" {
		t.Fatalf("start after stop = %+v", u)
	}
	_, _ = f.StopBatch(ctx, []string{"bad"})
	if u, _ := f.StartUnitWait(ctx, "bad"); u.ActiveState != "failed" {
		t.Fatalf("scripted start = %+v", u)
	}
}

func TestStartUnitsRestoresLiveState(t *testing.T) {
	ctx := context.Background()
	f := &fake.Systemd{}
	if s, _ := f.StopBatch(ctx, []string{"a"}); !reflect.DeepEqual(s, []string{"a"}) {
		t.Fatalf("first stop = %v", s)
	}
	if err := f.StartUnits(ctx, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if u, _ := f.Unit(ctx, "a"); u.ActiveState != "active" {
		t.Fatalf("after start = %+v", u)
	}
	if s, _ := f.StopBatch(ctx, []string{"a"}); !reflect.DeepEqual(s, []string{"a"}) {
		t.Fatalf("second stop = %v", s)
	}
}

func TestStopBatchDedupesAndUnitClonesSlices(t *testing.T) {
	ctx := context.Background()
	f := &fake.Systemd{Units: map[string]sysd.UnitInfo{"a": {After: []string{"x"}}}}
	if s, _ := f.StopBatch(ctx, []string{"a", "a"}); !reflect.DeepEqual(s, []string{"a"}) {
		t.Fatalf("stopped = %v", s)
	}
	if got := f.CallLog(); got[0] != "stopbatch a" {
		t.Fatalf("call = %q", got[0])
	}
	u, _ := f.Unit(ctx, "a")
	u.After[0] = "mutated"
	if f.Units["a"].After[0] != "x" {
		t.Fatal("Unit leaked its After slice")
	}
}

func TestUpdateAffectsLaterCalls(t *testing.T) {
	ctx := context.Background()
	f := &fake.Systemd{}
	f.Update(func(f *fake.Systemd) { f.Units = map[string]sysd.UnitInfo{"a": {ActiveState: "inactive"}} })
	if s, _ := f.StopBatch(ctx, []string{"a"}); len(s) != 0 {
		t.Fatalf("stopped = %v", s)
	}
}

func TestStartUnitWaitResult(t *testing.T) {
	ctx := context.Background()
	f := &fake.Systemd{
		Units:      map[string]sysd.UnitInfo{"scripted": {Result: "timeout"}, "keep": {RemainAfterExit: true}},
		StartState: map[string]string{"bad": "failed", "scripted": "failed"},
	}
	for name, want := range map[string]string{"ok": "success", "bad": "exit-code", "scripted": "timeout"} {
		if u, _ := f.StartUnitWait(ctx, name); u.Result != want {
			t.Errorf("%s: result %q, want %q", name, u.Result, want)
		}
	}
	if u, _ := f.Unit(ctx, "keep"); !u.RemainAfterExit {
		t.Errorf("RemainAfterExit not carried: %+v", u)
	}
}

func TestStartUnitsReportsUnitsNotActive(t *testing.T) {
	f := &fake.Systemd{StartState: map[string]string{"bad": "failed"}}
	err := f.StartUnits(context.Background(), []string{"good", "bad"})
	if err == nil || err.Error() != "bad: failed" {
		t.Fatalf("err = %v", err)
	}
	if got := f.CallLog(); !reflect.DeepEqual(got, []string{"start good", "start bad"}) {
		t.Fatalf("calls = %q", got)
	}
}
