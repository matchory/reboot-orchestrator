// Package sysd is the boundary to systemd and logind. Everything that talks to
// the init system goes through Systemd so it can be faked in tests.
package sysd

import (
	"context"
	"strings"
	"time"
)

// The fixed transient units; hook commands get theirs from
// hook.TransientUnitName.
const (
	SentinelUnit        = "reboot-orchestrator-sentinel.service"
	SentinelMetricsUnit = "reboot-orchestrator-sentinel-metrics.service"
	StopBatchUnit       = "reboot-orchestrator-stop-batch.service"
)

type ExecSpec struct {
	Unit            string
	Argv            []string
	Env             []string
	EnvironmentFile string
	User            string
	Group           string
	Timeout         time.Duration
	StateDirectory  string
}

type ExecResult struct {
	ExitCode int
	TimedOut bool
}

type UnitInfo struct {
	Name            string
	Description     string
	Type            string
	ActiveState     string
	Result          string
	After           []string
	Before          []string
	ExecMainStatus  int
	RemainAfterExit bool
	// User is the service's User=, empty for root or unset.
	User string
}

type Inhibitor struct {
	What string
	Who  string
	Why  string
	Mode string
}

type Systemd interface {
	// RunTransient runs a oneshot transient unit with TimeoutStartSec=Timeout
	// (RuntimeMaxSec= does not apply to oneshot units), CollectMode=
	// inactive-or-failed and ExecStartEx flag no-env-expand, and waits for it
	// to exit. Cancelling ctx stops the unit before RunTransient returns.
	RunTransient(ctx context.Context, s ExecSpec) (ExecResult, error)
	TargetWants(ctx context.Context, target string) ([]string, error)
	Unit(ctx context.Context, name string) (UnitInfo, error)
	// StartUnitWait starts the unit, waits for the job and returns the unit's
	// state after it. A job result other than "done" or "failed" (the unit
	// ran and failed; Result and ExecMainStatus say how) is an error.
	StartUnitWait(ctx context.Context, name string) (UnitInfo, error)
	StopUnit(ctx context.Context, name string) error
	ResetFailed(ctx context.Context, name string) error
	// StopBatch stops units in one transaction; stopped are the units that
	// were active before and are now inactive or failed. On an error, stopped
	// also holds the units whose stop may still be under way.
	StopBatch(ctx context.Context, units []string) (stopped []string, err error)
	// StartUnits starts every unit, waits for the start jobs and returns an
	// error naming each unit that did not come back active.
	StartUnits(ctx context.Context, units []string) error
	FailedServices(ctx context.Context) ([]string, error)
	TimerEnabledActive(ctx context.Context, name string) (bool, error)
	Inhibitors(ctx context.Context) ([]Inhibitor, error)
	// Reboot calls logind Reboot(false).
	Reboot(ctx context.Context) error
	// ShuttingDown reports whether a shutdown is under way: logind's
	// PreparingForShutdown or systemd's SystemState "stopping".
	ShuttingDown(ctx context.Context) (bool, error)
	NTPSynchronized(ctx context.Context) (bool, error)
	// ActiveUnits returns units matching the globs in state active or activating.
	ActiveUnits(ctx context.Context, patterns []string) ([]string, error)
}

// IsUp reports whether a unit in this ActiveState= is running.
func IsUp(state string) bool { return state == "active" || state == "reloading" }

// IsStopped reports whether a unit in this ActiveState= has stopped.
func IsStopped(state string) bool { return state == "inactive" || state == "failed" }

// BlocksShutdown reports whether the inhibitor holds back a shutdown.
func BlocksShutdown(i Inhibitor) bool {
	if i.Mode != "block" && i.Mode != "block-weak" {
		return false
	}
	for _, w := range strings.Split(i.What, ":") {
		if w == "shutdown" {
			return true
		}
	}
	return false
}
