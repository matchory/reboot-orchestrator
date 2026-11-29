// Package postboot implements `restore` and `health-check`, which finish a
// reboot after boot.
package postboot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/clock"
	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/hookexec"
	"github.com/matchory/reboot-orchestrator/internal/host"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/runner"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

const retryInterval = 15 * time.Second

type PostBoot struct {
	Paths     paths.Paths
	Sys       sysd.Systemd
	Clock     clock.Clock
	Log       *slog.Logger
	FleetLock runner.FleetLocker // nil if unconfigured
}

func (p *PostBoot) log() *slog.Logger {
	if p.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return p.Log
}

func (p *PostBoot) exec() hookexec.Exec {
	return hookexec.Exec{Paths: p.Paths, Sys: p.Sys, Log: p.log()}
}

func (p *PostBoot) store() *state.Store {
	return &state.Store{Dir: p.Paths.Abs(p.Paths.StateDir())}
}

// Restore undoes every recorded drain, most recent first, from the command
// recorded at drain time. Failed restores are retried until HealthCheckSec.
// It refuses while a run is in progress, whose own abort restores its drains.
func (p *PostBoot) Restore(ctx context.Context) error {
	unlock, err := host.LockRun(p.Paths)
	if errors.Is(err, host.ErrLocked) {
		return errors.New("run in progress")
	}
	if err != nil {
		return fmt.Errorf("run lock: %w", err)
	}
	// Not held while restoring: a run that starts meanwhile blocks on the
	// drain records.
	unlock()
	cfg, err := config.Load(p.Paths)
	if err != nil {
		// Records carry everything a restore needs, so they still run.
		p.log().Error("invalid config, restoring with default timeouts", "err", err)
		cfg = config.Default()
	}
	st := p.store()
	deadline := p.Clock.Now().Add(cfg.Timeouts.HealthCheck)
	for {
		recs, err := st.Drains()
		if err != nil {
			return fmt.Errorf("reading drain records: %w", err)
		}
		var failures []string
		for _, rec := range slices.Backward(recs) {
			if err := p.exec().Restore(ctx, st, rec); err != nil {
				p.log().Error("restore failed", "hook", rec.Hook, "err", err)
				failures = append(failures, err.Error())
			}
		}
		if len(failures) == 0 {
			return nil
		}
		if err := p.retry(ctx, deadline); err != nil {
			return fmt.Errorf("%s (%w)", strings.Join(failures, "; "), err)
		}
	}
}

var errDeadline = errors.New("gave up at the HealthCheckSec deadline")

// retry waits for the next attempt, or errors when it would start after the
// deadline or the wait was interrupted.
func (p *PostBoot) retry(ctx context.Context, deadline time.Time) error {
	if p.Clock.Now().Add(retryInterval).After(deadline) {
		return errDeadline
	}
	if err := p.Clock.Sleep(ctx, retryInterval); err != nil {
		return fmt.Errorf("interrupted: %w", err)
	}
	return nil
}
