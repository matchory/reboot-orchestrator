package hook

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/unitfile"
)

type Discovery struct {
	Hooks   []Hook
	Skipped []string // a condition was false
}

var nameRE = regexp.MustCompile(`^[a-z0-9@._-]+\.hook$`)

func Discover(p paths.Paths, ceilings map[Phase]time.Duration) (Discovery, error) {
	return discoverFS(p.HookDirs(), p.FS(), ceilings)
}

// discoverFS returns no partial result on error: one invalid hook blocks the run.
func discoverFS(dirs []string, fsys fs.FS, ceilings map[Phase]time.Duration) (Discovery, error) {
	names, err := unitfile.List(dirs, ".hook", fsys)
	if err != nil {
		return Discovery{}, err
	}
	var d Discovery
	for _, n := range names {
		if !nameRE.MatchString(n) {
			return Discovery{}, fmt.Errorf("%s: invalid hook name", n)
		}
		f, err := unitfile.Load(n, dirs, fsys)
		if err != nil {
			return Discovery{}, err
		}
		if f.Masked {
			continue
		}
		h, err := Parse(f, ceilings)
		if err != nil {
			return Discovery{}, err
		}
		ok, err := conditionsHold(f, fsys)
		if err != nil {
			return Discovery{}, fmt.Errorf("%s: %w", n, err)
		}
		if !ok {
			d.Skipped = append(d.Skipped, n)
			continue
		}
		d.Hooks = append(d.Hooks, h)
	}
	return d, nil
}

func conditionsHold(f *unitfile.File, fsys fs.FS) (bool, error) {
	for _, c := range f.Values(section, "ConditionPathExists") {
		neg := strings.HasPrefix(c, "!")
		path := strings.TrimPrefix(c, "!")
		if !strings.HasPrefix(path, "/") {
			return false, fmt.Errorf("ConditionPathExists=%s: not an absolute path", c)
		}
		_, err := fs.Stat(fsys, strings.TrimPrefix(path, "/"))
		exists := err == nil
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("ConditionPathExists=%s: %w", c, err)
		}
		if exists == neg {
			return false, nil
		}
	}
	return true, nil
}
