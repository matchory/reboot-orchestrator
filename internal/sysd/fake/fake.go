// Package fake is a scriptable, deterministic in-memory sysd.Systemd.
//
// Configure it through the exported fields before use. To change them while
// other goroutines use the fake, go through Update, which holds the mutex;
// read the call history with CallLog. Direct field access is only safe while
// nothing else touches the fake.
//
// Calls records every method call in order, one string each:
//
//	run <unit> <argv0>      RunTransient
//	wants <target>          TargetWants
//	unit <name>             Unit
//	startwait <name>        StartUnitWait
//	stop <name>             StopUnit
//	resetfailed <name>      ResetFailed
//	stopbatch a,b           StopBatch, names sorted
//	start <name>            StartUnits, one entry per unit in the given order
//	failed                  FailedServices
//	timer <name>            TimerEnabledActive
//	inhibitors              Inhibitors
//	reboot                  Reboot
//	shuttingdown            ShuttingDown
//	ntp                     NTPSynchronized
//	active p1,p2            ActiveUnits, patterns in the given order
//
// A unit missing from Units (or with an empty ActiveState) is "active"
// everywhere. StopUnit and StopBatch set stopped units to "inactive";
// StopBatch stops the units that are up or activating.
// StartUnitWait and StartUnits set the unit's live state to StartState[name],
// "active" by default, regardless of its current state; StartUnitWait returns
// the resulting UnitInfo, with Result "success", or "exit-code" for a failed
// state, unless Units sets one. StartUnits errors for every unit whose
// resulting state is not up (sysd.IsUp). StopBatch ignores duplicate names.
package fake

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

type Systemd struct {
	mu sync.Mutex

	// Results holds RunTransient results per unit name, consumed in order;
	// when exhausted or absent the exit code is 0.
	Results map[string][]sysd.ExecResult
	// OnRun, when set, replaces Results. It runs without the mutex held.
	OnRun func(sysd.ExecSpec) (sysd.ExecResult, error)

	Calls []string

	Wants map[string][]string
	Units map[string]sysd.UnitInfo
	// StartState is the scripted state a unit reaches when started; default "active".
	StartState     map[string]string
	StopBatchFails bool
	InhibitorsList []sysd.Inhibitor
	RebootErr      error
	// ShutdownPending is what ShuttingDown reports unless ShuttingDownErr is set.
	ShutdownPending bool
	ShuttingDownErr error
	Failed          []string
	Synced          bool
	TimerOn         bool
	Active          []string
	ActiveErr       error
}

var _ sysd.Systemd = (*Systemd)(nil)

// Update runs fn with the mutex held.
func (f *Systemd) Update(fn func(*Systemd)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

// CallLog returns a copy of Calls.
func (f *Systemd) CallLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.Calls)
}

func (f *Systemd) record(s string) { f.Calls = append(f.Calls, s) }

func (f *Systemd) startState(name string) string {
	if st := f.StartState[name]; st != "" {
		return st
	}
	return "active"
}

func (f *Systemd) setState(name, state string) {
	if f.Units == nil {
		f.Units = map[string]sysd.UnitInfo{}
	}
	u := f.Units[name]
	u.Name = name
	u.ActiveState = state
	f.Units[name] = u
}

// unitCopy keeps callers from changing the fake's slices.
func unitCopy(u sysd.UnitInfo) sysd.UnitInfo {
	u.After, u.Before = slices.Clone(u.After), slices.Clone(u.Before)
	return u
}

func (f *Systemd) RunTransient(_ context.Context, s sysd.ExecSpec) (sysd.ExecResult, error) {
	f.mu.Lock()
	argv0 := ""
	if len(s.Argv) > 0 {
		argv0 = s.Argv[0]
	}
	f.record("run " + s.Unit + " " + argv0)
	onRun := f.OnRun
	var res sysd.ExecResult
	if onRun == nil {
		if q := f.Results[s.Unit]; len(q) > 0 {
			res = q[0]
			f.Results[s.Unit] = q[1:]
		}
	}
	f.mu.Unlock()
	if onRun != nil {
		return onRun(s)
	}
	return res, nil
}

func (f *Systemd) TargetWants(_ context.Context, target string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("wants " + target)
	return slices.Clone(f.Wants[target]), nil
}

func (f *Systemd) Unit(_ context.Context, name string) (sysd.UnitInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("unit " + name)
	u := f.Units[name]
	if u.ActiveState == "" {
		u.ActiveState = "active"
	}
	u.Name = name
	return unitCopy(u), nil
}

func (f *Systemd) StartUnitWait(_ context.Context, name string) (sysd.UnitInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("startwait " + name)
	f.setState(name, f.startState(name))
	u := f.Units[name]
	if u.Result == "" {
		u.Result = "success"
		if u.ActiveState == "failed" {
			u.Result = "exit-code"
		}
	}
	return unitCopy(u), nil
}

func (f *Systemd) StopUnit(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("stop " + name)
	f.setState(name, "inactive")
	return nil
}

func (f *Systemd) ResetFailed(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("resetfailed " + name)
	return nil
}

func (f *Systemd) StopBatch(_ context.Context, units []string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := slices.Compact(slices.Sorted(slices.Values(units)))
	f.record("stopbatch " + strings.Join(names, ","))
	var stopped []string
	for _, n := range names {
		if st := f.Units[n].ActiveState; st == "" || sysd.IsUp(st) || st == "activating" {
			stopped = append(stopped, n)
		}
	}
	if f.StopBatchFails {
		if len(stopped) > 1 {
			stopped = stopped[:1]
		}
		for _, n := range stopped {
			f.setState(n, "inactive")
		}
		return stopped, errors.New("fake: stop batch failed")
	}
	for _, n := range stopped {
		f.setState(n, "inactive")
	}
	return stopped, nil
}

func (f *Systemd) StartUnits(_ context.Context, units []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var errs []error
	for _, n := range units {
		f.record("start " + n)
		st := f.startState(n)
		f.setState(n, st)
		if !sysd.IsUp(st) {
			errs = append(errs, fmt.Errorf("%s: %s", n, st))
		}
	}
	return errors.Join(errs...)
}

func (f *Systemd) FailedServices(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("failed")
	return slices.Clone(f.Failed), nil
}

func (f *Systemd) TimerEnabledActive(_ context.Context, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("timer " + name)
	return f.TimerOn, nil
}

func (f *Systemd) Inhibitors(context.Context) ([]sysd.Inhibitor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("inhibitors")
	return slices.Clone(f.InhibitorsList), nil
}

func (f *Systemd) Reboot(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("reboot")
	return f.RebootErr
}

func (f *Systemd) ShuttingDown(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("shuttingdown")
	if f.ShuttingDownErr != nil {
		return false, f.ShuttingDownErr
	}
	return f.ShutdownPending, nil
}

func (f *Systemd) NTPSynchronized(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("ntp")
	return f.Synced, nil
}

func (f *Systemd) ActiveUnits(_ context.Context, patterns []string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("active " + strings.Join(patterns, ","))
	if f.ActiveErr != nil {
		return nil, f.ActiveErr
	}
	return slices.Clone(f.Active), nil
}
