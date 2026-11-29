// Package hookexec runs hook commands and phase target members, for `run` and
// for the post-boot restore and health check.
package hookexec

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

// Exec runs hook actions and target members as transient or existing units,
// with a reason file each, logging to Log (nil discards).
type Exec struct {
	Paths paths.Paths
	Sys   sysd.Systemd
	Log   *slog.Logger
}

func (e Exec) log() *slog.Logger {
	if e.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return e.Log
}

// Spec is the transient unit that runs one action of a .hook file, its
// timeout capped by the phase's ceiling.
func (e Exec) Spec(h hook.Hook, action string, argv []string, ceiling time.Duration) sysd.ExecSpec {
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
			"REBOOT_ORCHESTRATOR_REASON_FILE=" + e.reasonPath(unit),
		},
		EnvironmentFile: h.EnvironmentFile,
		User:            h.User,
		Group:           h.Group,
		Timeout:         timeout,
		StateDirectory:  "reboot-orchestrator/hooks/" + h.Name,
	}
}

// MemberResult is how a target member's run went. Detail says why it did not
// pass: "exited <n>", "failed with result <r>" or "killed after <n>s".
type MemberResult struct {
	OK, Temporary bool
	Detail        string
}

// RunMember starts a oneshot target member and waits for it, stopping it once
// it overruns timeout. A member that did not pass is reset so it does not
// trip failed-unit checks. The error is for failures to talk to systemd.
func (e Exec) RunMember(ctx context.Context, name string, timeout time.Duration) (MemberResult, error) {
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	u, err := e.Sys.StartUnitWait(tctx, name)
	if err != nil {
		if ctx.Err() != nil || tctx.Err() == nil {
			return MemberResult{}, err
		}
		if err := e.Sys.StopUnit(ctx, name); err != nil {
			e.log().Error("stopping overrunning unit", "unit", name, "err", err)
		}
		e.resetFailed(ctx, name)
		return MemberResult{Detail: "killed after " + Seconds(timeout)}, nil
	}
	if u.ExecMainStatus == 0 && u.Result == "success" && u.ActiveState != "failed" {
		return MemberResult{OK: true}, nil
	}
	e.resetFailed(ctx, name)
	detail := fmt.Sprintf("exited %d", u.ExecMainStatus)
	if u.ExecMainStatus == 0 {
		detail = "failed with result " + u.Result
	}
	return MemberResult{Temporary: u.ExecMainStatus == 75, Detail: detail}, nil
}

func (e Exec) resetFailed(ctx context.Context, name string) {
	if err := e.Sys.ResetFailed(ctx, name); err != nil {
		e.log().Error("resetting failed unit", "unit", name, "err", err)
	}
}

// Restore runs a drain's restore from its record, never from the current hook
// file, and removes the record once the restore exited 0.
func (e Exec) Restore(ctx context.Context, st *state.Store, rec state.DrainRecord) error {
	spec := rec.Restore
	// Restoring matters more than the reason file, so it runs regardless.
	if _, err := e.PrepareReason(spec.Unit, spec.User, spec.Group); err != nil {
		e.log().Error("preparing restore reason file", "hook", rec.Hook, "err", err)
	}
	reasonFile := e.reasonPath(spec.Unit)
	res, err := e.Sys.RunTransient(ctx, spec)
	switch {
	case err != nil:
		return fmt.Errorf("restore %s: %w", rec.Hook, err)
	case res.TimedOut:
		return errors.New(e.Reason("restore", rec.Hook, reasonFile, "killed after "+Seconds(spec.Timeout)))
	case res.ExitCode != 0:
		return errors.New(e.Reason("restore", rec.Hook, reasonFile, fmt.Sprintf("exited %d", res.ExitCode)))
	}
	if err := st.RemoveDrain(rec.Hook); err != nil {
		return fmt.Errorf("restore %s: removing drain record: %w", rec.Hook, err)
	}
	return nil
}

// Reason is the hook's first reason line, else the detail.
func (e Exec) Reason(phase, name, reasonFile, detail string) string {
	if line := e.readReason(reasonFile); line != "" {
		return fmt.Sprintf("%s %s: %s", phase, name, line)
	}
	return fmt.Sprintf("%s %s %s", phase, name, detail)
}

func (e Exec) reasonPath(unit string) string { return path.Join(e.Paths.RunDir(), "reason", unit) }

// PrepareMemberReason is PrepareReason for a target member. A User= that does
// not resolve (DynamicUser=) leaves the file root's: the member still runs and
// only its reason may be lost.
func (e Exec) PrepareMemberReason(unit, userName string) (string, error) {
	logical, err := e.PrepareReason(unit, userName, "")
	var lerr lookupError
	if errors.As(err, &lerr) {
		e.log().Warn("reason file left owned by root", "unit", unit, "err", err)
		return e.reasonPath(unit), nil
	}
	return logical, err
}

type lookupError struct{ error }

// PrepareReason creates an empty reason file for unit, owned by userName (and
// groupName, else the user's primary group) when set so the hook can write it,
// and returns its logical path.
func (e Exec) PrepareReason(unit, userName, groupName string) (string, error) {
	logical := e.reasonPath(unit)
	real := e.Paths.Abs(logical)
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
		return "", lookupError{fmt.Errorf("User=%s: %w", userName, err)}
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return "", fmt.Errorf("User=%s: uid %q: %w", userName, u.Uid, err)
	}
	gidStr := u.Gid
	if groupName != "" {
		g, err := user.LookupGroup(groupName)
		if err != nil {
			return "", lookupError{fmt.Errorf("Group=%s: %w", groupName, err)}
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
func (e Exec) readReason(logical string) string {
	f, err := os.Open(e.Paths.Abs(logical))
	if err != nil {
		return ""
	}
	defer f.Close()
	line, _ := bufio.NewReader(io.LimitReader(f, 4096)).ReadString('\n')
	return strings.TrimSpace(line)
}

func Seconds(d time.Duration) string { return strconv.FormatFloat(d.Seconds(), 'f', -1, 64) + "s" }
