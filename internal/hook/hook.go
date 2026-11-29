// Package hook parses, discovers and orders hook files.
package hook

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/cmdline"
	"github.com/matchory/reboot-orchestrator/internal/duration"
	"github.com/matchory/reboot-orchestrator/internal/unitfile"
)

type Phase string

const (
	Precondition Phase = "precondition"
	Drain        Phase = "drain"
	Stop         Phase = "stop"
	Health       Phase = "health"
)

// Phases are the phases in the order a reboot runs them.
var Phases = []Phase{Precondition, Drain, Stop, Health}

func (p Phase) Valid() bool { return slices.Contains(Phases, p) }

var nameRE = regexp.MustCompile(`^[a-z0-9@._-]+\.hook$`)

// ValidName reports whether name is a valid hook file name; it also becomes
// a file name in the state directory.
func ValidName(name string) bool { return nameRE.MatchString(name) }

type Hook struct {
	Name        string // "x.hook", or a unit name for target members
	Phase       Phase
	Description string

	ExecStart, ExecRestore []string
	Unit                   string
	Timeout                time.Duration // LoadHooks fills in the phase ceiling when unset
	After, Before          []string

	EnvironmentFile, User, Group string

	FromTarget bool
	Sources    []string
}

const section = "Hook"

var (
	commonKeys = []string{"Phase", "Description", "ConditionPathExists"}
	execKeys   = []string{"ExecStart", "TimeoutSec", "After", "Before", "EnvironmentFile", "User", "Group"}
)

func allowedKeys(p Phase) []string {
	switch p {
	case Stop:
		return append([]string{"Unit"}, commonKeys...)
	case Drain:
		return slices.Concat(commonKeys, execKeys, []string{"ExecRestore"})
	default:
		return slices.Concat(commonKeys, execKeys)
	}
}

func Parse(f *unitfile.File, ceilings map[Phase]time.Duration) (Hook, error) {
	fail := func(format string, a ...any) (Hook, error) {
		return Hook{}, fmt.Errorf("%s: %s", f.Name, fmt.Sprintf(format, a...))
	}
	for _, a := range f.Assignments {
		if a.Section != section {
			return fail("%s:%d: unknown section [%s]", a.File, a.Line, a.Section)
		}
	}
	ph, ok := f.Last(section, "Phase")
	if !ok {
		return fail("Phase= is required")
	}
	h := Hook{Name: f.Name, Phase: Phase(ph), Sources: f.Sources}
	if !h.Phase.Valid() {
		return fail("unknown Phase=%s", ph)
	}
	allowed := allowedKeys(h.Phase)
	for _, a := range f.Assignments {
		if !slices.Contains(allowed, a.Key) {
			return fail("%s:%d: %s= is not allowed in phase %s", a.File, a.Line, a.Key, h.Phase)
		}
	}

	h.Description, _ = f.Last(section, "Description")
	if h.Phase == Stop {
		u, ok := f.Last(section, "Unit")
		if !ok {
			return fail("Unit= is required in phase stop")
		}
		if err := validUnitName(u); err != nil {
			return fail("Unit=%s: %v", u, err)
		}
		h.Unit = u
		return h, nil
	}

	var err error
	for _, c := range []struct {
		key string
		dst *[]string
	}{{"ExecStart", &h.ExecStart}, {"ExecRestore", &h.ExecRestore}} {
		v, ok := f.Last(section, c.key)
		if !ok {
			if c.key == "ExecStart" || h.Phase == Drain {
				return fail("%s= is required in phase %s", c.key, h.Phase)
			}
			continue
		}
		if *c.dst, err = cmdline.Split(v); err != nil {
			return fail("%s=: %v", c.key, err)
		}
	}
	if v, ok := f.Last(section, "TimeoutSec"); ok {
		if h.Timeout, err = duration.Parse(v); err != nil {
			return fail("TimeoutSec=: %v", err)
		}
		if h.Timeout <= 0 {
			return fail("TimeoutSec=%s must be positive", v)
		}
		if c, ok := ceilings[h.Phase]; ok && h.Timeout > c {
			return fail("TimeoutSec=%s exceeds the %s ceiling %s", v, h.Phase, c)
		}
	}
	h.After = f.Values(section, "After")
	h.Before = f.Values(section, "Before")
	h.EnvironmentFile, _ = f.Last(section, "EnvironmentFile")
	h.User, _ = f.Last(section, "User")
	h.Group, _ = f.Last(section, "Group")
	return h, nil
}

var unitNameRE = regexp.MustCompile(`^[a-zA-Z0-9:_.\\@-]+\.(service|socket|device|mount|automount|swap|target|path|timer|slice|scope)$`)

func validUnitName(u string) error {
	if len(u) > 255 || !unitNameRE.MatchString(u) || strings.HasPrefix(u, ".") {
		return fmt.Errorf("not a valid unit name")
	}
	if strings.Contains(u, "@.") {
		return fmt.Errorf("a template unit needs an instance")
	}
	return nil
}
