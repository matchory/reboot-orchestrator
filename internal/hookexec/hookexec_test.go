package hookexec

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
	"github.com/matchory/reboot-orchestrator/internal/sysd/fake"
)

func TestRunMember(t *testing.T) {
	for _, tc := range []struct {
		name       string
		unit       sysd.UnitInfo
		startState string
		want       Result
		reset      bool
	}{
		{name: "success", unit: sysd.UnitInfo{Type: "oneshot"}, want: Result{OK: true}},
		{name: "success, RemainAfterExit irrelevant", unit: sysd.UnitInfo{Type: "oneshot", RemainAfterExit: true}, want: Result{OK: true}},
		{name: "exit code", unit: sysd.UnitInfo{Type: "oneshot", Result: "exit-code", ExecMainStatus: 3}, want: Result{Reason: "precondition m.service exited 3"}, reset: true},
		{name: "exit 75 is temporary", unit: sysd.UnitInfo{Type: "oneshot", Result: "exit-code", ExecMainStatus: 75}, want: Result{Temporary: true, Reason: "precondition m.service exited 75"}, reset: true},
		{name: "non-success result", unit: sysd.UnitInfo{Type: "oneshot", Result: "timeout"}, want: Result{Reason: "precondition m.service failed with result timeout"}, reset: true},
		{name: "failed state", unit: sysd.UnitInfo{Type: "oneshot"}, startState: "failed", want: Result{Reason: "precondition m.service failed with result exit-code"}, reset: true},
		{name: "failed state with success result", unit: sysd.UnitInfo{Type: "oneshot", Result: "success"}, startState: "failed", want: Result{Reason: "precondition m.service failed with result success"}, reset: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake.Systemd{Units: map[string]sysd.UnitInfo{"m.service": tc.unit}}
			if tc.startState != "" {
				f.StartState = map[string]string{"m.service": tc.startState}
			}
			x := Exec{Paths: paths.Paths{Root: t.TempDir()}, Sys: f}
			a, err := x.Prepare(hook.Hook{Name: "m.service", Phase: hook.Precondition, FromTarget: true, Timeout: time.Minute}, "start")
			if err != nil {
				t.Fatal(err)
			}
			got, err := a.Run(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			reset := false
			for _, c := range f.CallLog() {
				if c == "resetfailed m.service" {
					reset = true
				}
			}
			if reset != tc.reset {
				t.Fatalf("reset %v, want %v", reset, tc.reset)
			}
		})
	}
}

func TestPrepareRefusesNoTimeout(t *testing.T) {
	x := Exec{Paths: paths.Paths{Root: t.TempDir()}, Sys: &fake.Systemd{}}
	if _, err := x.Prepare(hook.Hook{Name: "x.hook", Phase: hook.Precondition, ExecStart: []string{"/bin/true"}}, "start"); err == nil {
		t.Fatal("no error")
	}
}

func TestRunLogsHookStart(t *testing.T) {
	var log bytes.Buffer
	f := &fake.Systemd{Units: map[string]sysd.UnitInfo{"m.service": {Type: "oneshot"}}}
	x := Exec{Paths: paths.Paths{Root: t.TempDir()}, Sys: f, Log: slog.New(slog.NewTextHandler(&log, nil))}
	h := hook.Hook{Name: "m.service", Phase: hook.Precondition, Description: "Database is in sync", FromTarget: true, Timeout: time.Minute}
	a, err := x.Prepare(h, "start")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"hook=m.service", "phase=precondition", `description="Database is in sync"`} {
		if !strings.Contains(log.String(), s) {
			t.Fatalf("log %q lacks %s", log.String(), s)
		}
	}
}

func TestSpecDryRunEnvironment(t *testing.T) {
	h := hook.Hook{Name: "x.hook", Phase: hook.Precondition, ExecStart: []string{"/bin/true"}}
	for _, dry := range []bool{false, true} {
		x := Exec{Paths: paths.Paths{Root: t.TempDir()}, DryRun: dry}
		if got := slices.Contains(x.Spec(h, "start").Env, "REBOOT_ORCHESTRATOR_DRY_RUN=1"); got != dry {
			t.Fatalf("DryRun %v: env %v", dry, x.Spec(h, "start").Env)
		}
	}
}

func TestSpecRestoreContext(t *testing.T) {
	h := hook.Hook{Name: "x.hook", Phase: hook.Drain, ExecStart: []string{"/bin/true"}, ExecRestore: []string{"/bin/true"}}
	x := Exec{Paths: paths.Paths{Root: t.TempDir()}, RestoreContext: RestoreAfterBoot}
	if env := x.Spec(h, "restore").Env; env[len(env)-1] != "REBOOT_ORCHESTRATOR_RESTORE=after-boot" {
		t.Fatalf("restore env %v", env)
	}
	for _, kv := range x.Spec(h, "start").Env {
		if strings.HasPrefix(kv, "REBOOT_ORCHESTRATOR_RESTORE=") {
			t.Fatalf("start env %v", x.Spec(h, "start").Env)
		}
	}
}
