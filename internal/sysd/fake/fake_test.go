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
	f.StartUnits(ctx, []string{"a", "b"})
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
	f := &fake.Systemd{Units: map[string]sysd.UnitInfo{"bad": {ActiveState: "failed", Result: "exit-code"}}}
	if u, _ := f.Unit(ctx, "none"); u.Name != "none" || u.ActiveState != "inactive" {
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
