package hook

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/unitfile"
)

var ceilings = map[Phase]time.Duration{
	Precondition: 5 * time.Minute,
	Drain:        30 * time.Minute,
	Health:       10 * time.Minute,
}

func mf(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

func load(t *testing.T, name, body string) *unitfile.File {
	t.Helper()
	f, err := unitfile.Load(name, []string{"/h"}, fstest.MapFS{"h/" + name: mf(body)})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestParseDrain(t *testing.T) {
	h, err := Parse(load(t, "es.hook", `[Hook]
Description=Drain es
Phase=drain
ExecStart=runuser -u postgres -- psql -Atqc 'select 1'
ExecRestore=/bin/restore
TimeoutSec=10min
After=a.hook
After=b.hook
Before=c.hook
EnvironmentFile=/etc/env
User=u
Group=g
`), ceilings)
	if err != nil {
		t.Fatal(err)
	}
	want := Hook{
		Name: "es.hook", Phase: Drain, Description: "Drain es",
		ExecStart:   []string{"runuser", "-u", "postgres", "--", "psql", "-Atqc", "select 1"},
		ExecRestore: []string{"/bin/restore"},
		Timeout:     10 * time.Minute,
		After:       []string{"a.hook", "b.hook"}, Before: []string{"c.hook"},
		EnvironmentFile: "/etc/env", User: "u", Group: "g",
		Sources: []string{"/h/es.hook"},
	}
	if !reflect.DeepEqual(h, want) {
		t.Errorf("got %+v\nwant %+v", h, want)
	}
}

func TestParseDrainRequiresRestore(t *testing.T) {
	_, err := Parse(load(t, "a.hook", "[Hook]\nPhase=drain\nExecStart=/bin/a\n"), ceilings)
	if err == nil || !strings.Contains(err.Error(), "ExecRestore") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseRestoreOnlyDrain(t *testing.T) {
	_, err := Parse(load(t, "a.hook", "[Hook]\nPhase=health\nExecStart=/bin/a\nExecRestore=/bin/b\n"), ceilings)
	if err == nil {
		t.Fatal("want error")
	}
}

func TestParseStop(t *testing.T) {
	h, err := Parse(load(t, "a.hook", "[Hook]\nPhase=stop\nUnit=x.service\nDescription=d\nConditionPathExists=/x\n"), ceilings)
	if err != nil {
		t.Fatal(err)
	}
	if h.Unit != "x.service" || h.Phase != Stop || h.Description != "d" {
		t.Errorf("got %+v", h)
	}
}

func TestParseStopOnlyUnit(t *testing.T) {
	for _, extra := range []string{"ExecStart=/bin/a", "TimeoutSec=1min", "After=x.hook", "User=u"} {
		_, err := Parse(load(t, "a.hook", "[Hook]\nPhase=stop\nUnit=x.service\n"+extra+"\n"), ceilings)
		if err == nil {
			t.Errorf("%s: want error", extra)
		}
	}
	if _, err := Parse(load(t, "a.hook", "[Hook]\nPhase=stop\n"), ceilings); err == nil {
		t.Error("stop without Unit: want error")
	}
}

func TestParseUnitOnlyStop(t *testing.T) {
	_, err := Parse(load(t, "a.hook", "[Hook]\nPhase=health\nExecStart=/bin/a\nUnit=x.service\n"), ceilings)
	if err == nil {
		t.Fatal("want error")
	}
}

func TestParseRequiresExecStart(t *testing.T) {
	for _, p := range []string{"precondition", "health"} {
		if _, err := Parse(load(t, "a.hook", "[Hook]\nPhase="+p+"\n"), ceilings); err == nil {
			t.Errorf("%s: want error", p)
		}
	}
}

func TestParsePhase(t *testing.T) {
	for _, body := range []string{"[Hook]\nExecStart=/bin/a\n", "[Hook]\nPhase=nope\nExecStart=/bin/a\n"} {
		if _, err := Parse(load(t, "a.hook", body), ceilings); err == nil {
			t.Errorf("%q: want error", body)
		}
	}
}

func TestParseTimeoutAboveCeiling(t *testing.T) {
	_, err := Parse(load(t, "a.hook", "[Hook]\nPhase=drain\nExecStart=/bin/a\nExecRestore=/bin/b\nTimeoutSec=31min\n"), ceilings)
	if err == nil || !strings.Contains(err.Error(), "TimeoutSec") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Parse(load(t, "a.hook", "[Hook]\nPhase=drain\nExecStart=/bin/a\nExecRestore=/bin/b\nTimeoutSec=30min\n"), ceilings); err != nil {
		t.Fatalf("at ceiling: %v", err)
	}
}

func TestParseBadTimeout(t *testing.T) {
	if _, err := Parse(load(t, "a.hook", "[Hook]\nPhase=health\nExecStart=/bin/a\nTimeoutSec=soon\n"), ceilings); err == nil {
		t.Fatal("want error")
	}
}

func TestParseUnknownKey(t *testing.T) {
	_, err := Parse(load(t, "a.hook", "[Hook]\nPhase=health\nExecStart=/bin/a\nBogus=1\n"), ceilings)
	if err == nil || !strings.Contains(err.Error(), "Bogus") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseUnknownSection(t *testing.T) {
	_, err := Parse(load(t, "a.hook", "[Hook]\nPhase=health\nExecStart=/bin/a\n[Service]\nX=1\n"), ceilings)
	if err == nil || !strings.Contains(err.Error(), "Service") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseBadExecStart(t *testing.T) {
	if _, err := Parse(load(t, "a.hook", "[Hook]\nPhase=health\nExecStart='open\n"), ceilings); err == nil {
		t.Fatal("want error")
	}
}

func TestParseStopUnitName(t *testing.T) {
	for _, u := range []string{"x.service", "a-b@1.socket", "dev-sda1.device", `a\x2db.mount`, "multi-user.target", "x.timer", "x.path", "x.swap", "x.slice", "x.scope", "x.automount"} {
		if _, err := Parse(load(t, "a.hook", "[Hook]\nPhase=stop\nUnit="+u+"\n"), ceilings); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"x", "x.hook", "x.foo", ".service", "a b.service", "a/b.service", "x@.service", "x$.service", "a\x01.service", strings.Repeat("a", 250) + ".service"} {
		if _, err := Parse(load(t, "a.hook", "[Hook]\nPhase=stop\nUnit="+u+"\n"), ceilings); err == nil {
			t.Errorf("%q: want error", u)
		}
	}
}

func TestParseStopUnitNameMessages(t *testing.T) {
	for u, want := range map[string]string{"x.foo": "not a valid unit name", "x@.service": "needs an instance"} {
		_, err := Parse(load(t, "a.hook", "[Hook]\nPhase=stop\nUnit="+u+"\n"), ceilings)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", u, err, want)
		}
	}
}
