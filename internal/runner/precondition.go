package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

func (r *Runner) runPrecondition(ctx context.Context, cfg config.Config, h hook.Hook) (stepResult, Report) {
	ceiling := cfg.Timeouts.Precondition
	if h.FromTarget {
		return r.runPreconditionUnit(ctx, h.Name, ceiling)
	}
	spec := r.hookSpec(h, "start", h.ExecStart, ceiling)
	reasonFile, err := r.prepareReason(spec.Unit, h.User, h.Group)
	if err != nil {
		return stop, Report{Blocked, fmt.Sprintf("precondition %s: %v", h.Name, err)}
	}
	res, err := r.Sys.RunTransient(ctx, spec)
	if err != nil {
		return stop, Report{Failed, fmt.Sprintf("precondition %s: %v", h.Name, err)}
	}
	switch {
	case res.TimedOut:
		return r.preconditionFailed(h.Name, reasonFile, false, "killed after "+seconds(spec.Timeout))
	case res.ExitCode != 0:
		return r.preconditionFailed(h.Name, reasonFile, res.ExitCode == 75, fmt.Sprintf("exited %d", res.ExitCode))
	}
	return proceed, Report{}
}

// hookSpec is the transient unit that runs one action of a .hook file, its
// timeout capped by the phase's ceiling.
func (r *Runner) hookSpec(h hook.Hook, action string, argv []string, ceiling time.Duration) sysd.ExecSpec {
	unit := hook.TransientUnitName(h.Phase, action, h.Name)
	timeout := ceiling
	if h.Timeout > 0 && h.Timeout < ceiling {
		timeout = h.Timeout
	}
	return sysd.ExecSpec{
		Unit: unit,
		Argv: argv,
		Env: []string{
			"REBOOT_ORCHESTRATOR_PHASE=" + string(h.Phase),
			"REBOOT_ORCHESTRATOR_ACTION=" + action,
			"REBOOT_ORCHESTRATOR_REASON_FILE=" + r.reasonPath(unit),
		},
		EnvironmentFile: h.EnvironmentFile,
		User:            h.User,
		Group:           h.Group,
		Timeout:         timeout,
		StateDirectory:  "reboot-orchestrator/hooks/" + h.Name,
	}
}

func (r *Runner) runPreconditionUnit(ctx context.Context, name string, timeout time.Duration) (stepResult, Report) {
	reasonFile, err := r.prepareReason(name, "", "")
	if err != nil {
		return stop, Report{Blocked, fmt.Sprintf("precondition %s: %v", name, err)}
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	u, err := r.Sys.StartUnitWait(tctx, name)
	if err != nil {
		if ctx.Err() != nil || tctx.Err() == nil {
			return stop, Report{Failed, fmt.Sprintf("precondition %s: %v", name, err)}
		}
		if err := r.Sys.StopUnit(ctx, name); err != nil {
			r.log().Error("stopping overrunning precondition unit", "unit", name, "err", err)
		}
		r.resetFailed(ctx, name)
		return r.preconditionFailed(name, reasonFile, false, "killed after "+seconds(timeout))
	}
	if u.ExecMainStatus == 0 && u.Result == "success" && u.ActiveState != "failed" {
		return proceed, Report{}
	}
	r.resetFailed(ctx, name)
	detail := fmt.Sprintf("exited %d", u.ExecMainStatus)
	if u.ExecMainStatus == 0 {
		detail = "failed with result " + u.Result
	}
	return r.preconditionFailed(name, reasonFile, u.ExecMainStatus == 75, detail)
}

func (r *Runner) resetFailed(ctx context.Context, name string) {
	if err := r.Sys.ResetFailed(ctx, name); err != nil {
		r.log().Error("resetting failed precondition unit", "unit", name, "err", err)
	}
}

func (r *Runner) preconditionFailed(name, reasonFile string, temporary bool, detail string) (stepResult, Report) {
	reason := r.hookReason(hook.Precondition, name, reasonFile, detail)
	if temporary {
		return tempFail, Report{Blocked, reason}
	}
	return stop, Report{Blocked, reason}
}

// hookReason is the hook's first reason line, else the detail.
func (r *Runner) hookReason(phase hook.Phase, name, reasonFile, detail string) string {
	if line := r.readReason(reasonFile); line != "" {
		return fmt.Sprintf("%s %s: %s", phase, name, line)
	}
	return fmt.Sprintf("%s %s %s", phase, name, detail)
}

func (r *Runner) reasonPath(unit string) string { return path.Join(r.Paths.RunDir(), "reason", unit) }

// prepareReason creates an empty reason file for unit, owned by userName (and
// groupName, else the user's primary group) when set so the hook can write it,
// and returns its logical path.
func (r *Runner) prepareReason(unit, userName, groupName string) (string, error) {
	logical := r.reasonPath(unit)
	real := r.Paths.Abs(logical)
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		return "", fmt.Errorf("reason file: %w", err)
	}
	// Recreated rather than truncated, so a previous owner keeps no access.
	if err := os.Remove(real); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("reason file: %w", err)
	}
	f, err := os.OpenFile(real, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", fmt.Errorf("reason file: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("reason file: %w", err)
	}
	if userName == "" {
		return logical, nil
	}
	u, err := user.Lookup(userName)
	if err != nil {
		return "", fmt.Errorf("User=%s: %w", userName, err)
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return "", fmt.Errorf("User=%s: uid %q: %w", userName, u.Uid, err)
	}
	gidStr := u.Gid
	if groupName != "" {
		g, err := user.LookupGroup(groupName)
		if err != nil {
			return "", fmt.Errorf("Group=%s: %w", groupName, err)
		}
		gidStr = g.Gid
	}
	gid, err := strconv.Atoi(gidStr)
	if err != nil {
		return "", fmt.Errorf("gid %q: %w", gidStr, err)
	}
	if err := os.Chown(real, uid, gid); err != nil {
		return "", fmt.Errorf("reason file: %w", err)
	}
	return logical, nil
}

// readReason returns the first line of the reason file, or "".
func (r *Runner) readReason(logical string) string {
	f, err := os.Open(r.Paths.Abs(logical))
	if err != nil {
		return ""
	}
	defer f.Close()
	line, _ := bufio.NewReader(io.LimitReader(f, 4096)).ReadString('\n')
	return strings.TrimSpace(line)
}
