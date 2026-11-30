package runner

import (
	"context"
	"fmt"

	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/hookexec"
)

func (r *Runner) runPrecondition(ctx context.Context, h hook.Hook, dryRun bool) (stepResult, Report) {
	x := r.exec()
	x.DryRun = dryRun
	a, err := x.Prepare(h, "start")
	if err != nil {
		return stop, Report{Blocked, fmt.Sprintf("precondition %s: %v", h.Name, err)}
	}
	res, err := a.Run(ctx)
	switch {
	case err != nil:
		return stop, Report{Failed, fmt.Sprintf("precondition %s: %v", h.Name, err)}
	case res.OK:
		return proceed, Report{}
	case res.Temporary:
		return tempFail, Report{Blocked, res.Reason}
	}
	return stop, Report{Blocked, res.Reason}
}

func (r *Runner) exec() hookexec.Exec {
	return hookexec.Exec{Paths: r.Paths, Sys: r.Sys, Log: r.Log}
}
