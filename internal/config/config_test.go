package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/paths"
)

func write(t *testing.T, root, name, content string) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const dropin = "etc/reboot-orchestrator/reboot-orchestrator.conf.d/"

func TestDefaultConfig(t *testing.T) {
	c := Default()
	if !reflect.DeepEqual(c.MaintenanceWindows, []string{"01:00 3h"}) || c.TimeZone != time.UTC ||
		c.RetryInterval != 5*time.Minute || c.PreRebootDelay != 40*time.Second ||
		!reflect.DeepEqual(c.SentinelPaths, []string{"/run/reboot-required"}) ||
		c.Timeouts.Precondition != 5*time.Minute || c.Timeouts.Drain != 30*time.Minute ||
		c.Timeouts.Health != time.Minute || c.Timeouts.HealthCheck != 10*time.Minute ||
		!c.FailOnFailedUnits || c.FleetLock.Group != "default" || c.FleetLock.LockReleaseDelay != 0 ||
		c.RandomizedDelay != nil || c.Cutoff != nil {
		t.Errorf("unexpected defaults: %+v", c)
	}
}

func TestLoadNoFilesIsDefault(t *testing.T) {
	c, err := Load(paths.Paths{Root: t.TempDir()})
	if err != nil || !reflect.DeepEqual(c, Default()) {
		t.Errorf("got %+v, %v", c, err)
	}
}

func TestLoadOverrides(t *testing.T) {
	root := t.TempDir()
	write(t, root, dropin+"10.conf", "[Reboot]\nPreRebootDelaySec=10s\nRequireHooks=drain stop\nCutoffSec=1h\nTimeZone=Europe/Berlin\n[HealthCheck]\nFailOnFailedUnits=no\n")
	c, err := Load(paths.Paths{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if c.PreRebootDelay != 10*time.Second || !reflect.DeepEqual(c.RequireHooks, []string{"drain", "stop"}) ||
		c.Cutoff == nil || *c.Cutoff != time.Hour || c.TimeZone.String() != "Europe/Berlin" || c.FailOnFailedUnits {
		t.Errorf("got %+v", c)
	}
	if c.CutoffDuration() != time.Hour {
		t.Errorf("cutoff = %v", c.CutoffDuration())
	}
}

func TestLoadEmptyResetsList(t *testing.T) {
	root := t.TempDir()
	write(t, root, dropin+"10.conf", "[RebootSentinel]\nPath=\nPath=/a\n")
	c, err := Load(paths.Paths{Root: root})
	if err != nil || !reflect.DeepEqual(c.SentinelPaths, []string{"/a"}) {
		t.Errorf("got %v, %v", c.SentinelPaths, err)
	}
}

func TestLoadListReplacesDefaultThenAppends(t *testing.T) {
	root := t.TempDir()
	write(t, root, dropin+"10.conf", "[RebootSentinel]\nPath=/a\nPath=/b\n")
	c, err := Load(paths.Paths{Root: root})
	if err != nil || !reflect.DeepEqual(c.SentinelPaths, []string{"/a", "/b"}) {
		t.Errorf("got %v, %v", c.SentinelPaths, err)
	}
}

func TestLoadErrors(t *testing.T) {
	for name, tc := range map[string]struct{ conf, want string }{
		"unknown key":     {"[Reboot]\nEnabled=no\n", "Enabled"},
		"unknown section": {"[Nope]\nX=1\n", "Nope"},
		"bad group":       {"[FleetLock]\nGroup=a/b\n", "Group"},
		"bad bool":        {"[HealthCheck]\nFailOnFailedUnits=maybe\n", "FailOnFailedUnits"},
		"bad duration":    {"[Reboot]\nRetryIntervalSec=soon\n", "RetryIntervalSec"},
		"bad zone":        {"[Reboot]\nTimeZone=Mars/Base\n", "TimeZone"},
		"bad hook phase":  {"[Reboot]\nRequireHooks=drain reboot\n", "reboot"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			write(t, root, dropin+"10.conf", tc.conf)
			_, err := Load(paths.Paths{Root: root})
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "10.conf:") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestLoadWindowValidated(t *testing.T) {
	old := validateWindow
	defer func() { validateWindow = old }()
	validateWindow = func(string) error { return os.ErrInvalid }
	root := t.TempDir()
	write(t, root, dropin+"10.conf", "[Reboot]\nMaintenanceWindow=garbage\n")
	if _, err := Load(paths.Paths{Root: root}); err == nil {
		t.Error("want error")
	}
}

func TestLoadMaskedDropinContributesNothing(t *testing.T) {
	root := t.TempDir()
	write(t, root, "usr/lib/reboot-orchestrator/reboot-orchestrator.conf.d/10.conf", "[Reboot]\nPreRebootDelaySec=99s\n")
	write(t, root, dropin+"10.conf", "")
	c, err := Load(paths.Paths{Root: root})
	if err != nil || c.PreRebootDelay != 40*time.Second {
		t.Errorf("PreRebootDelay = %v, %v", c.PreRebootDelay, err)
	}
}

func TestCutoffDefault(t *testing.T) {
	if got := Default().CutoffDuration(); got != 30*time.Minute+40*time.Second {
		t.Errorf("got %v", got)
	}
}
