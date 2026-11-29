package config

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // static binary on hosts without zoneinfo

	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/unitfile"
)

type Config struct {
	MaintenanceWindows []string
	TimeZone           *time.Location
	RandomizedDelay    *time.Duration // nil: derived from the windows and cutoff
	RetryInterval      time.Duration
	Cutoff             *time.Duration // nil: Timeouts.Drain + PreRebootDelay
	PreRebootDelay     time.Duration
	RequireHooks       []string
	SentinelPaths      []string
	SentinelCommand    []string
	Timeouts           struct{ Precondition, Drain, Health, HealthCheck time.Duration }
	FailOnFailedUnits  bool
	FleetLock          struct {
		URL              string
		Group            string
		LockReleaseDelay time.Duration
	}
	TextfileDirectory string
}

// validateWindow is replaced by window.Parse once that package exists.
var validateWindow = func(string) error { return nil }

var groupRe = regexp.MustCompile(`^[a-zA-Z0-9.-]+$`)

func Default() Config {
	c := Config{
		MaintenanceWindows: []string{"01:00 3h"},
		TimeZone:           time.UTC,
		RetryInterval:      5 * time.Minute,
		PreRebootDelay:     40 * time.Second,
		SentinelPaths:      []string{"/run/reboot-required"},
		FailOnFailedUnits:  true,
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

// Load applies the base file and drop-ins over the defaults. A list key's
// first assignment replaces its default; an empty assignment clears it.
func Load(p paths.Paths) (Config, error) {
	// The fs is rooted at p.Root, so the search dirs are the unprefixed ones.
	logical := paths.Paths{}
	f, err := unitfile.LoadDropins(logical.ConfigFile(), logical.ConfigDropinDirs(), p.FS())
	if err != nil {
		return Config{}, err
	}
	c := Default()
	seen := map[string]bool{}
	for _, a := range f.Assignments {
		if err := c.apply(a, seen); err != nil {
			return Config{}, fmt.Errorf("%s:%d: %s=%q: %w", a.File, a.Line, a.Key, a.Value, err)
		}
	}
	return c, nil
}

func (c *Config) apply(a unitfile.Assignment, seen map[string]bool) error {
	id := a.Section + "." + a.Key
	list := func(dst *[]string, v string) {
		if !seen[id] {
			*dst = nil
			seen[id] = true
		}
		if v == "" {
			*dst = nil
			return
		}
		*dst = append(*dst, v)
	}
	dur := func(dst *time.Duration) error {
		d, err := ParseDuration(a.Value)
		*dst = d
		return err
	}
	optDur := func(dst **time.Duration) error {
		if a.Value == "" {
			*dst = nil
			return nil
		}
		d, err := ParseDuration(a.Value)
		*dst = &d
		return err
	}
	switch id {
	case "Reboot.MaintenanceWindow":
		if a.Value != "" {
			if err := validateWindow(a.Value); err != nil {
				return err
			}
		}
		list(&c.MaintenanceWindows, a.Value)
	case "Reboot.TimeZone":
		loc, err := time.LoadLocation(a.Value)
		if err != nil {
			return err
		}
		c.TimeZone = loc
	case "Reboot.RandomizedDelaySec":
		return optDur(&c.RandomizedDelay)
	case "Reboot.RetryIntervalSec":
		return dur(&c.RetryInterval)
	case "Reboot.CutoffSec":
		return optDur(&c.Cutoff)
	case "Reboot.PreRebootDelaySec":
		return dur(&c.PreRebootDelay)
	case "Reboot.RequireHooks":
		var phases []string
		for _, ph := range strings.Fields(a.Value) {
			switch ph {
			case "precondition", "drain", "stop", "health":
				phases = append(phases, ph)
			default:
				return fmt.Errorf("unknown phase %q", ph)
			}
		}
		if !seen[id] {
			c.RequireHooks = nil
			seen[id] = true
		}
		if len(phases) == 0 {
			c.RequireHooks = nil
		}
		c.RequireHooks = append(c.RequireHooks, phases...)
	case "RebootSentinel.Path":
		list(&c.SentinelPaths, a.Value)
	case "RebootSentinel.Command":
		c.SentinelCommand = strings.Fields(a.Value)
	case "Timeouts.PreconditionSec":
		return dur(&c.Timeouts.Precondition)
	case "Timeouts.DrainSec":
		return dur(&c.Timeouts.Drain)
	case "Timeouts.HealthSec":
		return dur(&c.Timeouts.Health)
	case "Timeouts.HealthCheckSec":
		return dur(&c.Timeouts.HealthCheck)
	case "HealthCheck.FailOnFailedUnits":
		switch strings.ToLower(a.Value) {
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
		if !groupRe.MatchString(a.Value) {
			return fmt.Errorf("group must match %s", groupRe)
		}
		c.FleetLock.Group = a.Value
	case "FleetLock.LockReleaseDelaySec":
		return dur(&c.FleetLock.LockReleaseDelay)
	case "Metrics.TextfileDirectory":
		c.TextfileDirectory = a.Value
	default:
		return fmt.Errorf("unknown key in section [%s]", a.Section)
	}
	return nil
}
