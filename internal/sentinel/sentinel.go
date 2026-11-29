// Package sentinel decides whether the host needs a reboot.
package sentinel

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/state"
)

// Check reports a reboot required when any path exists, else by the
// command's exit status (0 required, 1 not). Anything unclear is an error,
// never "not required".
func Check(ctx context.Context, p paths.Paths, sentinelPaths []string, command []string, run func(ctx context.Context, argv []string) (int, error)) (required bool, err error) {
	fsys := p.FS()
	for _, path := range sentinelPaths {
		_, err := fs.Stat(fsys, strings.TrimPrefix(path, "/"))
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("sentinel path %s: %w", path, err)
		}
	}
	if len(command) == 0 {
		return false, nil
	}
	code, err := run(ctx, command)
	if err != nil {
		return false, fmt.Errorf("sentinel command: %w", err)
	}
	switch code {
	case 0:
		return true, nil
	case 1:
		return false, nil
	}
	return false, fmt.Errorf("sentinel command exited %d", code)
}

// UpdateSince records the first sighting of a required reboot and forgets it
// once none is.
func UpdateSince(s *state.Store, required bool, now int64) error {
	if !required {
		return s.ClearRequiredSince()
	}
	since, err := s.RequiredSince()
	if err != nil {
		return err
	}
	if since != 0 {
		return nil
	}
	return s.SetRequiredSince(now)
}
