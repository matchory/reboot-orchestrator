package runner

import (
	"context"
	"fmt"

	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

// TargetHooks returns the units wanted by the phase's target as hooks.
func TargetHooks(ctx context.Context, sys sysd.Systemd, phase hook.Phase) ([]hook.Hook, error) {
	target := "reboot-orchestrator-" + string(phase) + ".target"
	names, err := sys.TargetWants(ctx, target)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", target, err)
	}
	var hooks []hook.Hook
	for _, n := range names {
		u, err := sys.Unit(ctx, n)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		if (phase == hook.Precondition || phase == hook.Health) && u.Type != "oneshot" {
			return nil, fmt.Errorf("%s: wanted by %s but Type=%s, not oneshot", n, target, u.Type)
		}
		// Starting an active unit is a no-op, so its old status would pass.
		if (phase == hook.Precondition || phase == hook.Health) && u.RemainAfterExit {
			return nil, fmt.Errorf("%s: wanted by %s but has RemainAfterExit=yes", n, target)
		}
		h := hook.Hook{Name: n, Phase: phase, Description: u.Description, FromTarget: true, After: u.After, Before: u.Before, User: u.User}
		if phase == hook.Stop {
			h.Unit = n
		}
		hooks = append(hooks, h)
	}
	return hooks, nil
}
