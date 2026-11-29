package config

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // static binary on hosts without zoneinfo

	"github.com/matchory/reboot-orchestrator/internal/cmdline"
	"github.com/matchory/reboot-orchestrator/internal/duration"
	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/unitfile"
	"github.com/matchory/reboot-orchestrator/internal/window"
)

type Config struct {
	Windows           []window.Spec
	TimeZone          *time.Location
	RandomizedDelay   *time.Duration // nil: derived from the windows and cutoff
	RetryInterval     time.Duration
	Cutoff            *time.Duration // nil: Timeouts.Drain + PreRebootDelay
	PreRebootDelay    time.Duration
	RequireHooks      []hook.Phase
	SentinelPaths     []string
	SentinelCommand   []string
	Timeouts          Timeouts
	FailOnFailedUnits bool
	FleetLock         struct {
		URL              string
		Group            string
		LockReleaseDelay time.Duration
	}
	TextfileDirectory string
}

type Timeouts struct{ Precondition, Drain, Health, HealthCheck time.Duration }

// Ceilings are the per-phase limits a hook's TimeoutSec= may not exceed, and
// its timeout when it sets none. Stop hooks have none.
func (t Timeouts) Ceilings() map[hook.Phase]time.Duration {
	return map[hook.Phase]time.Duration{hook.Precondition: t.Precondition, hook.Drain: t.Drain, hook.Health: t.Health}
}

var groupRe = regexp.MustCompile(`^[a-zA-Z0-9.-]+$`)

func Default() Config {
	c := Config{
		Windows:           []window.Spec{{Hour: 1, Length: 3 * time.Hour, Raw: "01:00 3h"}},
		TimeZone:          time.UTC,
		RetryInterval:     5 * time.Minute,
		PreRebootDelay:    40 * time.Second,
		SentinelPaths:     []string{"/run/reboot-required"},
		FailOnFailedUnits: true,
	}
	c.Timeouts.Precondition = 5 * time.Minute
	c.Timeouts.Drain = 30 * time.Minute
	c.Timeouts.Health = time.Minute
	c.Timeouts.HealthCheck = 10 * time.Minute
	c.FleetLock.Group = "default"
	return c
}

func (c Config) CutoffDuration() time.Duration {
	if c.Cutoff != nil {
		return *c.Cutoff
	}
	return c.Timeouts.Drain + c.PreRebootDelay
}

// TextfileDir is the metrics directory as an OS path, "" when unset.
func (c Config) TextfileDir(p paths.Paths) string {
	if c.TextfileDirectory == "" {
		return ""
	}
	return p.Abs(c.TextfileDirectory)
}

// Load reads the base file and drop-ins and applies them with FromFile.
func Load(p paths.Paths) (Config, error) {
	f, err := unitfile.LoadDropins(p.ConfigFile(), p.ConfigDropinDirs(), p.FS())
	if err != nil {
		return Config{}, err
	}
	return FromFile(f)
}

// FromFile applies f's assignments over the defaults. A list key's first
// assignment replaces its default; an empty assignment clears a list and
// resets a scalar to its default, as in systemd.
func FromFile(f *unitfile.File) (Config, error) {
	c, def := Default(), Default()
	seen := map[string]bool{}
	for _, a := range f.Assignments {
		if err := c.apply(a, def, seen); err != nil {
			return Config{}, fmt.Errorf("%s:%d: %s=%q: %w", a.File, a.Line, a.Key, a.Value, err)
		}
	}
	return c, nil
}

// setList applies one assignment of a list key: the first replaces the
// default, an empty one (no values) clears the list.
func setList[T any](dst *[]T, first bool, vs ...T) {
	if first || len(vs) == 0 {
		*dst = nil
	}
	*dst = append(*dst, vs...)
}

func (c *Config) apply(a unitfile.Assignment, def Config, seen map[string]bool) error {
	id := a.Section + "." + a.Key
	first := !seen[id]
	seen[id] = true
	dur := func(dst *time.Duration, d0 time.Duration) error {
		if a.Value == "" {
			*dst = d0
			return nil
		}
		d, err := duration.Parse(a.Value)
		if err != nil {
			return err
		}
		*dst = d
		return nil
	}
	positive := func(dst *time.Duration, d0 time.Duration) error {
		var d time.Duration
		if err := dur(&d, d0); err != nil {
			return err
		}
		if d <= 0 {
			return fmt.Errorf("must be positive")
		}
		*dst = d
		return nil
	}
	optDur := func(dst **time.Duration) error {
		if a.Value == "" {
			*dst = nil
			return nil
		}
		d, err := duration.Parse(a.Value)
		if err != nil {
			return err
		}
		*dst = &d
		return nil
	}
	switch id {
	case "Reboot.MaintenanceWindow":
		var ws []window.Spec
		if a.Value != "" {
			w, err := window.Parse(a.Value)
			if err != nil {
				return err
			}
			ws = append(ws, w)
		}
		setList(&c.Windows, first, ws...)
	case "Reboot.TimeZone":
		if a.Value == "" {
			c.TimeZone = def.TimeZone
			return nil
		}
		if a.Value == "Local" {
			return fmt.Errorf("Local depends on the host; use an IANA name")
		}
		loc, err := time.LoadLocation(a.Value)
		if err != nil {
			return err
		}
		c.TimeZone = loc
	case "Reboot.RandomizedDelaySec":
		return optDur(&c.RandomizedDelay)
	case "Reboot.RetryIntervalSec":
		return positive(&c.RetryInterval, def.RetryInterval)
	case "Reboot.CutoffSec":
		return optDur(&c.Cutoff)
	case "Reboot.PreRebootDelaySec":
		return dur(&c.PreRebootDelay, def.PreRebootDelay)
	case "Reboot.RequireHooks":
		var phases []hook.Phase
		for _, ph := range strings.Fields(a.Value) {
			if !hook.Phase(ph).Valid() {
				return fmt.Errorf("unknown phase %q", ph)
			}
			phases = append(phases, hook.Phase(ph))
		}
		setList(&c.RequireHooks, first, phases...)
	case "RebootSentinel.Path":
		var ps []string
		if a.Value != "" {
			ps = append(ps, a.Value)
		}
		setList(&c.SentinelPaths, first, ps...)
	case "RebootSentinel.Command":
		if a.Value == "" {
			c.SentinelCommand = nil
			return nil
		}
		words, err := cmdline.Split(a.Value)
		if err != nil {
			return err
		}
		c.SentinelCommand = words
	case "Timeouts.PreconditionSec":
		return positive(&c.Timeouts.Precondition, def.Timeouts.Precondition)
	case "Timeouts.DrainSec":
		return positive(&c.Timeouts.Drain, def.Timeouts.Drain)
	case "Timeouts.HealthSec":
		return positive(&c.Timeouts.Health, def.Timeouts.Health)
	case "Timeouts.HealthCheckSec":
		return positive(&c.Timeouts.HealthCheck, def.Timeouts.HealthCheck)
	case "HealthCheck.FailOnFailedUnits":
		switch strings.ToLower(a.Value) {
		case "":
			c.FailOnFailedUnits = def.FailOnFailedUnits
		case "1", "yes", "true", "on":
			c.FailOnFailedUnits = true
		case "0", "no", "false", "off":
			c.FailOnFailedUnits = false
		default:
			return fmt.Errorf("not a boolean")
		}
	case "FleetLock.URL":
		c.FleetLock.URL = a.Value
	case "FleetLock.Group":
		if a.Value == "" {
			c.FleetLock.Group = def.FleetLock.Group
			return nil
		}
		if !groupRe.MatchString(a.Value) {
			return fmt.Errorf("group must match %s", groupRe)
		}
		c.FleetLock.Group = a.Value
	case "FleetLock.LockReleaseDelaySec":
		return dur(&c.FleetLock.LockReleaseDelay, def.FleetLock.LockReleaseDelay)
	case "Metrics.TextfileDirectory":
		c.TextfileDirectory = a.Value
	default:
		return fmt.Errorf("unknown key in section [%s]", a.Section)
	}
	return nil
}
