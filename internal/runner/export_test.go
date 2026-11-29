package runner

import (
	"strings"
	"testing"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

func TestSentinelRun(t *testing.T) {
	e := newEnv(t)
	cfg := loadCfg(t, e)
	e.sys.OnRun = func(s sysd.ExecSpec) (sysd.ExecResult, error) {
		if s.Unit != "custom.service" || s.Timeout != cfg.Timeouts.Precondition {
			t.Errorf("spec %+v", s)
		}
		return sysd.ExecResult{ExitCode: 3}, nil
	}
	code, err := SentinelRun(e.sys, cfg, "custom.service")(t.Context(), []string{"/bin/x"})
	if err != nil || code != 3 {
		t.Errorf("got %d %v", code, err)
	}
	e.sys.OnRun = func(sysd.ExecSpec) (sysd.ExecResult, error) { return sysd.ExecResult{TimedOut: true}, nil }
	if _, err := SentinelRun(e.sys, cfg, "custom.service")(t.Context(), []string{"/bin/x"}); err == nil || !strings.Contains(err.Error(), "killed after") {
		t.Errorf("timeout: %v", err)
	}
}

func loadCfg(t *testing.T, e *env) config.Config {
	t.Helper()
	cfg, err := config.Load(e.p)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestOutcomeKeptInStateWithoutMetrics(t *testing.T) {
	e := newEnv(t)
	e.config("[Reboot]\nMaintenanceWindow=01:00 3h\nRequireHooks=drain\n")
	want(t, e.run(Options{}), Blocked, "RequireHooks=drain but there is no drain hook")
	got, ok, err := e.store().LastOutcome()
	if err != nil || !ok || got != (state.Outcome{Outcome: "blocked", Reason: "RequireHooks=drain but there is no drain hook", At: e.clock.T.Unix()}) {
		t.Fatalf("got %+v %v %v", got, ok, err)
	}
	e.config("[Reboot]\nBogus=1\n")
	e.run(Options{})
	if got, _, _ := e.store().LastOutcome(); got.Outcome != "failed" || !strings.HasPrefix(got.Reason, "invalid config: ") {
		t.Fatalf("invalid config: %+v", got)
	}
	e.run(Options{DryRun: true})
	if got, _, _ := e.store().LastOutcome(); got.Outcome != "failed" {
		t.Fatalf("dry run recorded: %+v", got)
	}
}
