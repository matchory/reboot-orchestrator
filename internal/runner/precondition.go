package runner

import (
	"context"
	"fmt"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/duration"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/hookexec"
)

func (r *Runner) runPrecondition(ctx context.Context, cfg config.Config, h hook.Hook) (stepResult, Report) {
	ceiling := cfg.Timeouts.Precondition
	if h.FromTarget {
		return r.runPreconditionUnit(ctx, h.Name, h.User, ceiling)
	}
	x := r.exec()
	spec := x.Spec(h, "start", h.ExecStart, ceiling)
	reasonFile, err := x.PrepareReason(spec.Unit, h.User, h.Group)
	if err != nil {
		return stop, Report{Blocked, fmt.Sprintf("precondition %s: %v", h.Name, err)}
	}
	res, err := r.Sys.RunTransient(ctx, spec)
	if err != nil {
		return stop, Report{Failed, fmt.Sprintf("precondition %s: %v", h.Name, err)}
	}
	switch {
	case res.TimedOut:
		return r.preconditionFailed(h.Name, reasonFile, false, "killed after "+duration.Seconds(spec.Timeout))
	case res.ExitCode != 0:
		return r.preconditionFailed(h.Name, reasonFile, res.ExitCode == 75, fmt.Sprintf("exited %d", res.ExitCode))
	}
	return proceed, Report{}
}

func (r *Runner) exec() hookexec.Exec {
	return hookexec.Exec{Paths: r.Paths, Sys: r.Sys, Log: r.log()}
}

func (r *Runner) runPreconditionUnit(ctx context.Context, name, userName string, timeout time.Duration) (stepResult, Report) {
	x := r.exec()
	reasonFile, err := x.PrepareMemberReason(name, userName)
	if err != nil {
		return stop, Report{Blocked, fmt.Sprintf("precondition %s: %v", name, err)}
	}
	res, err := x.RunMember(ctx, name, timeout)
	if err != nil {
		return stop, Report{Failed, fmt.Sprintf("precondition %s: %v", name, err)}
	}
	if res.OK {
		return proceed, Report{}
	}
	return r.preconditionFailed(name, reasonFile, res.Temporary, res.Detail)
}

func (r *Runner) preconditionFailed(name, reasonFile string, temporary bool, detail string) (stepResult, Report) {
	reason := r.exec().Reason(string(hook.Precondition), name, reasonFile, detail)
	if temporary {
		return tempFail, Report{Blocked, reason}
	}
	return stop, Report{Blocked, reason}
}
