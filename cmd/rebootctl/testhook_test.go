package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/host"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

const (
	thDrain = "[Hook]\nPhase=drain\nExecStart=/usr/bin/drain\nExecRestore=/usr/bin/restore\n"
	thPre   = "[Hook]\nPhase=precondition\nExecStart=/usr/bin/check\n"
)

func (e *tenv) hook(name, body string) { e.write("/etc/reboot-orchestrator/hooks/"+name, body) }

// reasonOn makes the unit write reason and exit code.
func (e *tenv) reasonOn(unit string, code int, reason string) {
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		if s.Unit != unit {
			return sysd.ExecResult{}, nil
		}
		for _, kv := range s.Env {
			if f, ok := strings.CutPrefix(kv, "REBOOT_ORCHESTRATOR_REASON_FILE="); ok && reason != "" {
				if err := os.WriteFile(e.env.Paths.Abs(f), []byte(reason+"\n"), 0o644); err != nil {
					e.t.Error(err)
				}
			}
		}
		return sysd.ExecResult{ExitCode: code}, nil
	}
}

func TestTestHookPass(t *testing.T) {
	e := newTenv(t)
	e.hook("x.hook", thPre)
	if code := e.do("test-hook", "x.hook"); code != 0 || strings.TrimSpace(e.stdout.String()) != "pass" {
		t.Fatalf("exit %d: %q %q", code, e.stdout.String(), e.stderr.String())
	}
}

func TestTestHookTempFail(t *testing.T) {
	e := newTenv(t)
	e.hook("x.hook", thPre)
	e.reasonOn(hook.TransientUnitName(hook.Precondition, "start", "x.hook"), 75, "cluster busy")
	if code := e.do("test-hook", "x.hook"); code != 75 || strings.TrimSpace(e.stdout.String()) != "temporary failure: precondition x.hook: cluster busy" {
		t.Fatalf("exit %d: %q", code, e.stdout.String())
	}
}

func TestTestHookFail(t *testing.T) {
	e := newTenv(t)
	e.hook("x.hook", thPre)
	e.reasonOn(hook.TransientUnitName(hook.Precondition, "start", "x.hook"), 3, "")
	if code := e.do("test-hook", "x.hook"); code != 1 || strings.TrimSpace(e.stdout.String()) != "failure: precondition x.hook exited 3" {
		t.Fatalf("exit %d: %q", code, e.stdout.String())
	}
}

func TestTestHookRestoreContext(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"test-hook", "d.hook", "--restore"}, "REBOOT_ORCHESTRATOR_RESTORE=aborted"},
		{[]string{"test-hook", "d.hook", "--restore", "--after-boot"}, "REBOOT_ORCHESTRATOR_RESTORE=after-boot"},
	} {
		e := newTenv(t)
		e.hook("d.hook", thDrain)
		var got sysd.ExecSpec
		e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) { got = s; return sysd.ExecResult{}, nil }
		if code := e.do(c.args...); code != 0 {
			t.Fatalf("%v: exit %d: %s", c.args, code, e.stderr.String())
		}
		if !slices.Equal(got.Argv, []string{"/usr/bin/restore"}) || !slices.Contains(got.Env, c.want) {
			t.Fatalf("%v: ran %+v", c.args, got)
		}
	}
}

func TestTestHookAfterBootNeedsRestore(t *testing.T) {
	e := newTenv(t)
	e.hook("d.hook", thDrain)
	if code := e.do("test-hook", "d.hook", "--after-boot"); code != 2 {
		t.Fatalf("exit %d", code)
	}
}

func TestTestHookDrainNotice(t *testing.T) {
	e := newTenv(t)
	e.hook("d.hook", thDrain)
	if code := e.do("test-hook", "d.hook"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	if !strings.Contains(e.stdout.String(), "drain in effect; undo it with: rebootctl test-hook d.hook --restore") {
		t.Fatalf("stdout %q", e.stdout.String())
	}
	if ds, err := e.store().Drains(); err != nil || len(ds) != 0 {
		t.Fatalf("drain records %+v %v", ds, err)
	}
	if o, ok, _ := e.store().LastOutcome(); ok {
		t.Fatalf("outcome recorded: %+v", o)
	}
}

func TestTestHookRefusesPendingRecord(t *testing.T) {
	e := newTenv(t)
	e.hook("d.hook", thDrain)
	if err := e.store().AddDrain(state.DrainRecord{Hook: "d.hook"}); err != nil {
		t.Fatal(err)
	}
	if code := e.do("test-hook", "d.hook", "--restore"); code != 1 || !strings.Contains(e.stderr.String(), "d.hook has a pending restore; run `rebootctl restore`") {
		t.Fatalf("exit %d: %q", code, e.stderr.String())
	}
	for _, c := range e.sys.CallLog() {
		if strings.HasPrefix(c, "run ") {
			t.Fatalf("ran %v", c)
		}
	}
}

func TestTestHookRefusesStop(t *testing.T) {
	e := newTenv(t)
	e.hook("s.hook", "[Hook]\nPhase=stop\nUnit=pg.service\n")
	if code := e.do("test-hook", "s.hook"); code != 1 || !strings.Contains(e.stderr.String(), "stop") {
		t.Fatalf("exit %d: %q", code, e.stderr.String())
	}
}

func TestTestHookRefusesWhileLocked(t *testing.T) {
	e := newTenv(t)
	e.hook("x.hook", thPre)
	unlock, err := host.LockRun(e.env.Paths)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if code := e.do("test-hook", "x.hook"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if len(e.sys.CallLog()) != 0 {
		t.Fatalf("calls %v", e.sys.CallLog())
	}
}

func TestTestHookSkipped(t *testing.T) {
	e := newTenv(t)
	e.hook("x.hook", thPre+"ConditionPathExists=/nowhere\n")
	if code := e.do("test-hook", "x.hook"); code != 0 || strings.TrimSpace(e.stdout.String()) != "skipped: x.hook (ConditionPathExists=/nowhere)" {
		t.Fatalf("exit %d: %q", code, e.stdout.String())
	}
}

func TestTestHookUnknown(t *testing.T) {
	e := newTenv(t)
	e.hook("x.hook", thPre)
	e.hook("d.hook", thDrain)
	if code := e.do("test-hook", "nope.hook"); code != 1 || !strings.Contains(e.stderr.String(), "d.hook, x.hook") {
		t.Fatalf("exit %d: %q", code, e.stderr.String())
	}
}

func TestTestHookTargetMember(t *testing.T) {
	e := newTenv(t)
	e.sys.Wants = map[string][]string{"reboot-orchestrator-precondition.target": {"db-ok.service"}}
	e.sys.Units = map[string]sysd.UnitInfo{"db-ok.service": {Type: "oneshot", ExecMainStatus: 1}}
	if code := e.do("test-hook", "db-ok.service"); code != 1 || strings.TrimSpace(e.stdout.String()) != "failure: precondition db-ok.service exited 1" {
		t.Fatalf("exit %d: %q %q", code, e.stdout.String(), e.stderr.String())
	}
}

func TestTestHookRestoreNeedsDrain(t *testing.T) {
	e := newTenv(t)
	e.hook("x.hook", thPre)
	if code := e.do("test-hook", "x.hook", "--restore"); code != 1 || !strings.Contains(e.stderr.String(), "only a drain has a restore") {
		t.Fatalf("exit %d: %q", code, e.stderr.String())
	}
}

func TestTestHookFailedDrainHintsRestore(t *testing.T) {
	for _, code := range []int{75, 3} {
		e := newTenv(t)
		e.hook("d.hook", thDrain)
		e.reasonOn(hook.TransientUnitName(hook.Drain, "start", "d.hook"), code, "half done")
		e.do("test-hook", "d.hook")
		if !strings.Contains(e.stdout.String(), "the drain may have done part of its work; undo it with: rebootctl test-hook d.hook --restore") {
			t.Fatalf("exit %d: stdout %q", code, e.stdout.String())
		}
	}
}
