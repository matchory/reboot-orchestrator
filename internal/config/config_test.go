package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/unitfile"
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
	if len(c.Windows) != 1 || c.Windows[0].Hour != 1 || c.Windows[0].Length != 3*time.Hour || c.TimeZone != time.UTC ||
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
	if c.PreRebootDelay != 10*time.Second || !reflect.DeepEqual(c.RequireHooks, []hook.Phase{hook.Drain, hook.Stop}) ||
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

func TestLoadSentinelCommand(t *testing.T) {
	root := t.TempDir()
	write(t, root, dropin+"10.conf", "[RebootSentinel]\nCommand=/bin/sh -c 'test -f /x'\n")
	c, err := Load(paths.Paths{Root: root})
	if err != nil || !reflect.DeepEqual(c.SentinelCommand, []string{"/bin/sh", "-c", "test -f /x"}) {
		t.Errorf("got %q, %v", c.SentinelCommand, err)
	}
	write(t, root, dropin+"10.conf", "[RebootSentinel]\nCommand=/bin/sh -c 'oops\n")
	if _, err := Load(paths.Paths{Root: root}); err == nil || !strings.Contains(err.Error(), "10.conf:2") {
		t.Errorf("err = %v", err)
	}
}

func TestLoadEmptyResetsToDefault(t *testing.T) {
	root := t.TempDir()
	write(t, root, dropin+"10.conf", "[Reboot]\nRetryIntervalSec=1s\nTimeZone=Europe/Berlin\n[FleetLock]\nGroup=x\n")
	write(t, root, dropin+"20.conf", "[Reboot]\nRetryIntervalSec=\nTimeZone=\n[FleetLock]\nGroup=\n")
	c, err := Load(paths.Paths{Root: root})
	if err != nil || c.RetryInterval != 5*time.Minute || c.TimeZone != time.UTC || c.FleetLock.Group != "default" {
		t.Errorf("got %+v, %v", c, err)
	}
}

func TestLoadTimeZoneLocalRejected(t *testing.T) {
	root := t.TempDir()
	write(t, root, dropin+"10.conf", "[Reboot]\nTimeZone=Local\n")
	if _, err := Load(paths.Paths{Root: root}); err == nil {
		t.Error("want error")
	}
}

func TestLoadFailedParseKeepsValue(t *testing.T) {
	var c Config
	c.RetryInterval = time.Minute
	err := c.apply(unitfileAssignment("Reboot", "RetryIntervalSec", "soon"), Default(), map[string]bool{})
	if err == nil || c.RetryInterval != time.Minute {
		t.Errorf("err=%v interval=%v", err, c.RetryInterval)
	}
}

func TestCutoffDefault(t *testing.T) {
	if got := Default().CutoffDuration(); got != 30*time.Minute+40*time.Second {
		t.Errorf("got %v", got)
	}
}

func unitfileAssignment(section, key, value string) unitfile.Assignment {
	return unitfile.Assignment{Section: section, Key: key, Value: value}
}

func TestLoadRejectsNonPositiveDurations(t *testing.T) {
	for _, kv := range []string{
		"[Reboot]\nRetryIntervalSec=0\n",
		"[Timeouts]\nPreconditionSec=0\n",
		"[Timeouts]\nDrainSec=0\n",
		"[Timeouts]\nHealthSec=0\n",
		"[Timeouts]\nHealthCheckSec=0\n",
	} {
		root := t.TempDir()
		write(t, root, dropin+"10.conf", kv)
		key := strings.SplitN(strings.Split(kv, "\n")[1], "=", 2)[0]
		_, err := Load(paths.Paths{Root: root})
		if err == nil || !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "10.conf:2") {
			t.Errorf("%s: err = %v", key, err)
		}
	}
}
