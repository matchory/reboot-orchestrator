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
	"slices"
	"strconv"
	"strings"

	"github.com/matchory/reboot-orchestrator/internal/duration"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/host"
	"github.com/matchory/reboot-orchestrator/internal/logging"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

// Exec runs hook actions and target members as transient or existing units,
// with a reason file each, logging to Log (nil discards). DryRun tells a
// .hook's command so it can skip side effects.
type Exec struct {
	Paths  paths.Paths
	Sys    sysd.Systemd
	Log    *slog.Logger
	DryRun bool
	// RestoreContext, if set, is passed to a restore action as
	// REBOOT_ORCHESTRATOR_RESTORE.
	RestoreContext string
}

// The values of REBOOT_ORCHESTRATOR_RESTORE: whether the host has rebooted
// since the drain.
const (
	RestoreAborted   = "aborted"
	RestoreAfterBoot = "after-boot"
)

// Spec is the transient unit that runs one action, "start" or "restore", of
// a .hook file.
func (e Exec) Spec(h hook.Hook, action string) sysd.ExecSpec {
	unit := hook.TransientUnitName(h.Phase, action, h.Name)
	argv := h.ExecStart
	if action == "restore" {
		argv = h.ExecRestore
	}
	env := []string{
		"REBOOT_ORCHESTRATOR_PHASE=" + string(h.Phase),
		"REBOOT_ORCHESTRATOR_ACTION=" + action,
		"REBOOT_ORCHESTRATOR_REASON_FILE=" + e.reasonPath(unit),
	}
	if e.DryRun {
		env = append(env, "REBOOT_ORCHESTRATOR_DRY_RUN=1")
	}
	if action == "restore" && e.RestoreContext != "" {
		env = append(env, "REBOOT_ORCHESTRATOR_RESTORE="+e.RestoreContext)
	}
	return sysd.ExecSpec{
		Unit:            unit,
		Argv:            argv,
		Env:             env,
		EnvironmentFile: h.EnvironmentFile,
		User:            h.User,
		Group:           h.Group,
		Timeout:         h.Timeout,
		StateDirectory:  "reboot-orchestrator/hooks/" + h.Name,
	}
}

// Result is how a hook action went. Reason says why it did not pass: the
// hook's first reason line, else "<phase> <name> exited <n>", "... failed
// with result <r>" or "... killed after <n>s".
type Result struct {
	OK, Temporary bool
	Reason        string
}

// ExitTemporary is EX_TEMPFAIL, a hook's "try again later".
const ExitTemporary = 75

// Action is one action of a hook, its reason file prepared.
type Action struct {
	e          Exec
	h          hook.Hook
	spec       sysd.ExecSpec // unset for a target member
	reasonFile string
}

// Prepare creates the reason file of h's action, resolving User= and Group=,
// so a caller can fail before anything runs.
func (e Exec) Prepare(h hook.Hook, action string) (Action, error) {
	// systemd reads a zero timeout as none at all.
	if h.Timeout <= 0 {
		return Action{}, errors.New("no timeout")
	}
	if !h.FromTarget {
		spec := e.Spec(h, action)
		if err := e.prepareReason(spec.Unit, h.User, h.Group); err != nil {
			return Action{}, err
		}
		return Action{e: e, h: h, spec: spec, reasonFile: e.reasonPath(spec.Unit)}, nil
	}
	err := e.prepareReason(h.Name, h.User, "")
	var lerr lookupError
	if errors.As(err, &lerr) {
		// A User= that does not resolve (DynamicUser=) leaves the file root's:
		// the member still runs and only its reason may be lost.
		logging.OrDiscard(e.Log).Warn("reason file left owned by root", "unit", h.Name, "err", err)
	} else if err != nil {
		return Action{}, err
	}
	return Action{e: e, h: h, reasonFile: e.reasonPath(h.Name)}, nil
}

// Run runs the action and waits for it: a .hook's command as a transient
// unit, a target member as itself, stopped once it overruns the hook's
// timeout. The error is for failures to talk to systemd.
func (a Action) Run(ctx context.Context) (Result, error) {
	logging.OrDiscard(a.e.Log).Info("running hook", "phase", a.h.Phase, "hook", a.h.Name, "description", a.h.Description)
	if a.h.FromTarget {
		return a.e.runMember(ctx, a.h, a.reasonFile)
	}
	return a.e.runSpec(ctx, string(a.h.Phase), a.h.Name, a.spec, a.reasonFile)
}

func (e Exec) runSpec(ctx context.Context, label, name string, spec sysd.ExecSpec, reasonFile string) (Result, error) {
	res, err := e.Sys.RunTransient(ctx, spec)
	switch {
	case err != nil:
		return Result{}, err
	case res.TimedOut:
		return e.failed(label, name, reasonFile, "killed after "+duration.Seconds(spec.Timeout), false), nil
	case res.ExitCode != 0:
		return e.failed(label, name, reasonFile, fmt.Sprintf("exited %d", res.ExitCode), res.ExitCode == ExitTemporary), nil
	}
	return Result{OK: true}, nil
}

// runMember resets a member that did not pass, so it does not trip
// failed-unit checks.
func (e Exec) runMember(ctx context.Context, h hook.Hook, reasonFile string) (Result, error) {
	label := string(h.Phase)
	tctx, cancel := context.WithTimeout(ctx, h.Timeout)
	defer cancel()
	u, err := e.Sys.StartUnitWait(tctx, h.Name)
	if err != nil {
		if ctx.Err() != nil || tctx.Err() == nil {
			return Result{}, err
		}
		if err := e.Sys.StopUnit(ctx, h.Name); err != nil {
			logging.OrDiscard(e.Log).Error("stopping overrunning unit", "unit", h.Name, "err", err)
		}
		e.resetFailed(ctx, h.Name)
		return e.failed(label, h.Name, reasonFile, "killed after "+duration.Seconds(h.Timeout), false), nil
	}
	if u.ExecMainStatus == 0 && u.Result == "success" && u.ActiveState != "failed" {
		return Result{OK: true}, nil
	}
	e.resetFailed(ctx, h.Name)
	detail := fmt.Sprintf("exited %d", u.ExecMainStatus)
	if u.ExecMainStatus == 0 {
		detail = "failed with result " + u.Result
	}
	return e.failed(label, h.Name, reasonFile, detail, u.ExecMainStatus == ExitTemporary), nil
}

func (e Exec) resetFailed(ctx context.Context, name string) {
	if err := e.Sys.ResetFailed(ctx, name); err != nil {
		logging.OrDiscard(e.Log).Error("resetting failed unit", "unit", name, "err", err)
	}
}

// failed words the reason: the hook's first reason line, else the detail.
func (e Exec) failed(label, name, reasonFile, detail string, temporary bool) Result {
	reason := fmt.Sprintf("%s %s %s", label, name, detail)
	if line := e.readReason(reasonFile); line != "" {
		reason = fmt.Sprintf("%s %s: %s", label, name, line)
	}
	return Result{Temporary: temporary, Reason: reason}
}

// Restore runs a drain's restore from its record, never from the current hook
// file, and removes the record once the restore exited 0.
func (e Exec) Restore(ctx context.Context, st *state.Store, rec state.DrainRecord) error {
	spec := rec.Restore
	spec.Env = append(slices.Clip(spec.Env), "REBOOT_ORCHESTRATOR_RESTORE="+e.restoreContext(rec))
	// Restoring matters more than the reason file, so it runs regardless.
	if err := e.prepareReason(spec.Unit, spec.User, spec.Group); err != nil {
		logging.OrDiscard(e.Log).Error("preparing restore reason file", "hook", rec.Hook, "err", err)
	}
	res, err := e.runSpec(ctx, "restore", rec.Hook, spec, e.reasonPath(spec.Unit))
	if err != nil {
		return fmt.Errorf("restore %s: %w", rec.Hook, err)
	}
	if !res.OK {
		return errors.New(res.Reason)
	}
	if err := st.RemoveDrain(rec.Hook); err != nil {
		return fmt.Errorf("restore %s: removing drain record: %w", rec.Hook, err)
	}
	return nil
}

// restoreContext is aborted only when the record's boot is provably the
// current one; an old record or an unreadable boot ID counts as a reboot.
func (e Exec) restoreContext(rec state.DrainRecord) string {
	if rec.BootID == "" {
		return RestoreAfterBoot
	}
	cur, err := host.CurrentBootID(e.Paths)
	if err != nil {
		logging.OrDiscard(e.Log).Error("reading the boot id for the restore context", "err", err)
		return RestoreAfterBoot
	}
	if cur == rec.BootID {
		return RestoreAborted
	}
	return RestoreAfterBoot
}

func (e Exec) reasonPath(unit string) string { return path.Join(e.Paths.RunDir(), "reason", unit) }

type lookupError struct{ error }

// prepareReason creates an empty reason file for unit, owned by userName (and
// groupName, else the user's primary group) when set so the hook can write it.
func (e Exec) prepareReason(unit, userName, groupName string) error {
	real := e.Paths.Abs(e.reasonPath(unit))
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		return fmt.Errorf("reason file: %w", err)
	}
	// Recreated rather than truncated, so a previous owner keeps no access.
	if err := os.Remove(real); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("reason file: %w", err)
	}
	f, err := os.OpenFile(real, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("reason file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("reason file: %w", err)
	}
	if userName == "" {
		return nil
	}
	u, err := user.Lookup(userName)
	if err != nil {
		return lookupError{fmt.Errorf("User=%s: %w", userName, err)}
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return fmt.Errorf("User=%s: uid %q: %w", userName, u.Uid, err)
	}
	gidStr := u.Gid
	if groupName != "" {
		g, err := user.LookupGroup(groupName)
		if err != nil {
			return lookupError{fmt.Errorf("Group=%s: %w", groupName, err)}
		}
		gidStr = g.Gid
	}
	gid, err := strconv.Atoi(gidStr)
	if err != nil {
		return fmt.Errorf("gid %q: %w", gidStr, err)
	}
	if err := os.Chown(real, uid, gid); err != nil {
		return fmt.Errorf("reason file: %w", err)
	}
	return nil
}

// WriteReason writes msg as the reason a hook gives, to the file its
// REBOOT_ORCHESTRATOR_REASON_FILE names.
func WriteReason(path, msg string) error {
	return os.WriteFile(path, []byte(msg+"\n"), 0o644)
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
