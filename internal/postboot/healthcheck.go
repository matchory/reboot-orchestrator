package postboot

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/duration"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/hookexec"
	"github.com/matchory/reboot-orchestrator/internal/host"
	"github.com/matchory/reboot-orchestrator/internal/metrics"
	"github.com/matchory/reboot-orchestrator/internal/runner"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

const (
	metricsFile = "reboot-orchestrator-health-check.prom"
	// With retryInterval, up to 2 min for NTP sync.
	ntpWaits = 8
)

// HealthCheck proves the reboot happened and the host is healthy, records the
// success and then releases the fleet lock. On failure the lock stays held.
func (p *PostBoot) HealthCheck(ctx context.Context) error {
	unlock, err := host.LockRun(p.Paths)
	if errors.Is(err, host.ErrLocked) {
		return errors.New("run in progress")
	}
	if err != nil {
		return fmt.Errorf("run lock: %w", err)
	}
	defer unlock()
	cfg, err := config.Load(p.Paths)
	if err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}
	st := p.store()
	lastOK, err := st.LastHealthOK()
	if err != nil {
		p.writeMetrics(cfg, false, nil)
		return fmt.Errorf("reading last health check time: %w", err)
	}
	if err := p.check(ctx, cfg, st, lastOK); err != nil {
		p.writeMetrics(cfg, false, &lastOK)
		return err
	}
	if err := p.waitForNTP(ctx); err != nil {
		p.writeMetrics(cfg, false, &lastOK)
		return fmt.Errorf("waiting for NTP sync: %w", err)
	}
	now := p.Clock.Now().Unix()
	if err := st.SetLastHealthOK(now); err != nil {
		p.writeMetrics(cfg, false, &lastOK)
		return fmt.Errorf("recording health check success: %w", err)
	}
	p.writeMetrics(cfg, true, &now)
	return p.releaseLock(ctx, cfg, st)
}

// check runs §7.4 health check steps 1–2.
func (p *PostBoot) check(ctx context.Context, cfg config.Config, st *state.Store, lastOK int64) error {
	lastReboot, err := st.LastReboot()
	if err != nil {
		return fmt.Errorf("reading last reboot time: %w", err)
	}
	recorded, err := st.BootID()
	if err != nil {
		return fmt.Errorf("reading recorded boot id: %w", err)
	}
	// Timestamps can be off (a clock unsynced at either end); the boot id
	// cannot.
	if recorded != "" {
		current, err := host.CurrentBootID(p.Paths)
		if err != nil {
			return fmt.Errorf("reading boot id: %w", err)
		}
		if recorded == current {
			return errors.New("reboot did not happen: boot id unchanged since the reboot was started")
		}
	} else if lastReboot > lastOK {
		return errors.New("no recorded boot id for the pending reboot")
	}

	deadline := p.Clock.Now().Add(cfg.Timeouts.HealthCheck)
	for {
		err := p.attempt(ctx, cfg, st)
		if err == nil {
			return nil
		}
		p.log().Info("health check failed", "reason", err)
		if rerr := p.retry(ctx, deadline); rerr != nil {
			return fmt.Errorf("%w (%w)", err, rerr)
		}
	}
}

// attempt ends at the first failure. A restore still under way counts as one:
// the health check service may start while the restore service still runs.
func (p *PostBoot) attempt(ctx context.Context, cfg config.Config, st *state.Store) error {
	drains, err := st.Drains()
	if err != nil {
		return fmt.Errorf("reading drain records: %w", err)
	}
	if len(drains) > 0 {
		names := make([]string, len(drains))
		for i, d := range drains {
			names[i] = d.Hook
		}
		return errors.New("restore pending: " + strings.Join(names, ", "))
	}
	if cfg.FailOnFailedUnits {
		units, err := p.Sys.FailedServices(ctx)
		if err != nil {
			return fmt.Errorf("listing failed units: %w", err)
		}
		var failed []string
		for _, u := range units {
			if !ownTransient(u) {
				failed = append(failed, u)
			}
		}
		if len(failed) > 0 {
			return errors.New("failed units: " + strings.Join(failed, ", "))
		}
	}
	hooks, _, err := runner.LoadHooks(ctx, p.Paths, p.Sys, cfg)
	if err != nil {
		return fmt.Errorf("invalid hooks: %w", err)
	}
	x := p.exec()
	for _, h := range hooks[hook.Health] {
		if err := p.runHealth(ctx, x, cfg, h); err != nil {
			return err
		}
	}
	return nil
}

func (p *PostBoot) runHealth(ctx context.Context, x hookexec.Exec, cfg config.Config, h hook.Hook) error {
	ceiling := cfg.Timeouts.Health
	if h.FromTarget {
		reasonFile, err := x.PrepareMemberReason(h.Name, h.User)
		if err != nil {
			return fmt.Errorf("health %s: %w", h.Name, err)
		}
		res, err := x.RunMember(ctx, h.Name, ceiling)
		if err != nil {
			return fmt.Errorf("health %s: %w", h.Name, err)
		}
		if !res.OK {
			return errors.New(x.Reason(string(hook.Health), h.Name, reasonFile, res.Detail))
		}
		return nil
	}
	spec := x.Spec(h, "start", h.ExecStart, ceiling)
	reasonFile, err := x.PrepareReason(spec.Unit, h.User, h.Group)
	if err != nil {
		return fmt.Errorf("health %s: %w", h.Name, err)
	}
	res, err := p.Sys.RunTransient(ctx, spec)
	switch {
	case err != nil:
		return fmt.Errorf("health %s: %w", h.Name, err)
	case res.TimedOut:
		return errors.New(x.Reason(string(hook.Health), h.Name, reasonFile, "killed after "+duration.Seconds(spec.Timeout)))
	case res.ExitCode != 0:
		return errors.New(x.Reason(string(hook.Health), h.Name, reasonFile, fmt.Sprintf("exited %d", res.ExitCode)))
	}
	return nil
}

// ownTransient reports whether unit is one of our transient units, which
// their phase judges. Our installed units, such as the restore service, count.
func ownTransient(unit string) bool {
	switch unit {
	case sysd.SentinelUnit, sysd.SentinelMetricsUnit, sysd.StopBatchUnit:
		return true
	}
	for _, ph := range []hook.Phase{hook.Precondition, hook.Drain, hook.Health} {
		if strings.HasPrefix(unit, "reboot-orchestrator-"+string(ph)+"-") {
			return true
		}
	}
	return false
}

// waitForNTP gives the clock a chance to sync before the success time is
// stamped, then goes on regardless unless interrupted.
func (p *PostBoot) waitForNTP(ctx context.Context) error {
	for i := 0; ; i++ {
		synced, err := p.Sys.NTPSynchronized(ctx)
		if err != nil {
			p.log().Error("reading NTP sync state", "err", err)
		}
		if synced {
			return nil
		}
		if i == ntpWaits {
			p.log().Warn("clock not synchronized, recording the health check time anyway")
			return nil
		}
		if err := p.Clock.Sleep(ctx, retryInterval); err != nil {
			return err
		}
	}
}

// releaseLock frees the fleet lock taken before the reboot. The record stays
// whenever the lock may still be held.
func (p *PostBoot) releaseLock(ctx context.Context, cfg config.Config, st *state.Store) error {
	_, held, err := st.LockHeld()
	if err != nil {
		return fmt.Errorf("reading fleet lock record: %w", err)
	}
	if !held {
		return nil
	}
	if p.FleetLock == nil {
		return errors.New("fleet lock recorded as held but no fleet lock is configured (release-lock to clear the record)")
	}
	if err := p.Clock.Sleep(ctx, cfg.FleetLock.LockReleaseDelay); err != nil {
		return fmt.Errorf("interrupted before releasing the fleet lock: %w", err)
	}
	if err := p.FleetLock.SteadyState(ctx); err != nil {
		return fmt.Errorf("releasing fleet lock: %w", err)
	}
	if err := st.ClearLockHeld(); err != nil {
		return fmt.Errorf("clearing fleet lock record: %w", err)
	}
	return nil
}

// writeMetrics leaves the success timestamp out when it is unknown.
func (p *PostBoot) writeMetrics(cfg config.Config, success bool, lastOK *int64) {
	v := 0.0
	if success {
		v = 1
	}
	gauge := func(name, help string, v float64) metrics.Family {
		return metrics.Family{Name: name, Help: help, Samples: []metrics.Sample{{Name: name, Value: v}}}
	}
	fams := []metrics.Family{gauge("reboot_orchestrator_health_check_success", "Last health check (0/1)", v)}
	if lastOK != nil {
		fams = append(fams, gauge("reboot_orchestrator_last_health_check_success_timestamp_seconds", "Last successful health check", float64(*lastOK)))
	}
	dir := ""
	if cfg.TextfileDirectory != "" {
		dir = p.Paths.Abs(cfg.TextfileDirectory)
	}
	if err := metrics.WriteTextfile(dir, metricsFile, fams); err != nil {
		p.log().Error("writing metrics", "err", err)
	}
}
