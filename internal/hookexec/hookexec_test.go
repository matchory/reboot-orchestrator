package hookexec

import (
	"context"
	"testing"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
	"github.com/matchory/reboot-orchestrator/internal/sysd/fake"
)

func TestRunMemberPassRule(t *testing.T) {
	for _, tc := range []struct {
		name       string
		unit       sysd.UnitInfo
		startState string
		want       MemberResult
		reset      bool
	}{
		{name: "success", unit: sysd.UnitInfo{Type: "oneshot"}, want: MemberResult{OK: true}},
		{name: "success, RemainAfterExit irrelevant", unit: sysd.UnitInfo{Type: "oneshot", RemainAfterExit: true}, want: MemberResult{OK: true}},
		{name: "exit code", unit: sysd.UnitInfo{Type: "oneshot", Result: "exit-code", ExecMainStatus: 3}, want: MemberResult{Detail: "exited 3"}, reset: true},
		{name: "exit 75 is temporary", unit: sysd.UnitInfo{Type: "oneshot", Result: "exit-code", ExecMainStatus: 75}, want: MemberResult{Temporary: true, Detail: "exited 75"}, reset: true},
		{name: "non-success result", unit: sysd.UnitInfo{Type: "oneshot", Result: "timeout"}, want: MemberResult{Detail: "failed with result timeout"}, reset: true},
		{name: "failed state", unit: sysd.UnitInfo{Type: "oneshot"}, startState: "failed", want: MemberResult{Detail: "failed with result exit-code"}, reset: true},
		{name: "failed state with success result", unit: sysd.UnitInfo{Type: "oneshot", Result: "success"}, startState: "failed", want: MemberResult{Detail: "failed with result success"}, reset: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake.Systemd{Units: map[string]sysd.UnitInfo{"m.service": tc.unit}}
			if tc.startState != "" {
				f.StartState = map[string]string{"m.service": tc.startState}
			}
			x := Exec{Paths: paths.Paths{Root: t.TempDir()}, Sys: f}
			got, err := x.RunMember(context.Background(), "m.service", time.Minute)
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
