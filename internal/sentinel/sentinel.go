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

type Result int

const (
	NotRequired Result = iota
	Required
)

// Check reports Required when any path exists, else by the command's exit
// status (0 required, 1 not). Anything unclear is an error, never NotRequired.
func Check(ctx context.Context, p paths.Paths, sentinelPaths []string, command []string, run func(ctx context.Context, argv []string) (int, error)) (Result, error) {
	fsys := p.FS()
	for _, path := range sentinelPaths {
		_, err := fs.Stat(fsys, strings.TrimPrefix(path, "/"))
		if err == nil {
			return Required, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return NotRequired, fmt.Errorf("sentinel path %s: %w", path, err)
		}
	}
	if len(command) == 0 {
		return NotRequired, nil
	}
	if run == nil {
		return NotRequired, errors.New("sentinel command set but no runner given")
	}
	code, err := run(ctx, command)
	if err != nil {
		return NotRequired, fmt.Errorf("sentinel command: %w", err)
	}
	switch code {
	case 0:
		return Required, nil
	case 1:
		return NotRequired, nil
	}
	return NotRequired, fmt.Errorf("sentinel command exited %d", code)
}

// UpdateSince records the first sighting of Required and forgets it on
// NotRequired.
func UpdateSince(s *state.Store, res Result, now int64) error {
	if res == NotRequired {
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
