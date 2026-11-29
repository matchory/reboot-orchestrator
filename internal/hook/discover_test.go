package hook

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/matchory/reboot-orchestrator/internal/paths"
)

const good = "[Hook]\nPhase=health\nExecStart=/bin/a\n"

func discover(t *testing.T, fsys fstest.MapFS) (Discovery, error) {
	t.Helper()
	return discoverFS(paths.Paths{}.HookDirs(), fsys, ceilings)
}

func TestDiscover(t *testing.T) {
	d, err := discover(t, fstest.MapFS{
		"etc/reboot-orchestrator/hooks/b.hook":     mf(good),
		"usr/lib/reboot-orchestrator/hooks/a.hook": mf(good),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Hooks) != 2 || d.Hooks[0].Name != "a.hook" || d.Hooks[1].Name != "b.hook" {
		t.Errorf("hooks = %+v", d.Hooks)
	}
}

func TestDiscoverMaskedOmitted(t *testing.T) {
	d, err := discover(t, fstest.MapFS{
		"etc/reboot-orchestrator/hooks/a.hook":     &fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte("/dev/null")},
		"usr/lib/reboot-orchestrator/hooks/a.hook": mf(good),
		"usr/lib/reboot-orchestrator/hooks/b.hook": mf(good),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Hooks) != 1 || d.Hooks[0].Name != "b.hook" || len(d.Skipped) != 0 {
		t.Errorf("got %+v", d)
	}
}

func TestDiscoverConditionSkips(t *testing.T) {
	cases := []struct {
		cond string
		skip bool
	}{
		{"!/etc/x", true},
		{"/etc/x", false},
		{"/etc/missing", true},
		{"!/etc/missing", false},
	}
	for _, c := range cases {
		d, err := discover(t, fstest.MapFS{
			"etc/x": mf(""),
			"usr/lib/reboot-orchestrator/hooks/a.hook": mf(good + "ConditionPathExists=" + c.cond + "\n"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if c.skip != (len(d.Skipped) == 1 && d.Skipped[0].Name == "a.hook" && len(d.Hooks) == 0) {
			t.Errorf("%s: %+v", c.cond, d)
		}
	}
}

func TestDiscoverAllConditionsMustHold(t *testing.T) {
	d, err := discover(t, fstest.MapFS{
		"etc/x": mf(""),
		"usr/lib/reboot-orchestrator/hooks/a.hook": mf(good + "ConditionPathExists=/etc/x\nConditionPathExists=/etc/y\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Skip{{Name: "a.hook", Phase: Health, Condition: "ConditionPathExists=/etc/y"}}
	if !slices.Equal(d.Skipped, want) {
		t.Errorf("got %+v", d)
	}
}

func TestDiscoverRelativeCondition(t *testing.T) {
	_, err := discover(t, fstest.MapFS{
		"usr/lib/reboot-orchestrator/hooks/a.hook": mf(good + "ConditionPathExists=etc/x\n"),
	})
	if err == nil {
		t.Fatal("want error")
	}
}

func TestDiscoverBadName(t *testing.T) {
	_, err := discover(t, fstest.MapFS{"usr/lib/reboot-orchestrator/hooks/Foo.hook": mf(good)})
	if err == nil || !strings.Contains(err.Error(), "Foo.hook") {
		t.Fatalf("err = %v", err)
	}
}

func TestDiscoverInvalidFails(t *testing.T) {
	d, err := discover(t, fstest.MapFS{
		"usr/lib/reboot-orchestrator/hooks/a.hook":   mf(good),
		"usr/lib/reboot-orchestrator/hooks/bad.hook": mf("[Hook]\nPhase=drain\nExecStart=/bin/a\n"),
	})
	if err == nil || !strings.Contains(err.Error(), "bad.hook") {
		t.Fatalf("err = %v", err)
	}
	if len(d.Hooks) != 0 || len(d.Skipped) != 0 {
		t.Errorf("partial result %+v", d)
	}
}

func TestDiscoverPublic(t *testing.T) {
	d, err := Discover(paths.Paths{Root: t.TempDir()}, ceilings)
	if err != nil || len(d.Hooks) != 0 {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestDiscoverPublicWithRoot(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("etc/reboot-orchestrator/hooks/a.hook", good+"ConditionPathExists=/etc/present\n")
	write("etc/reboot-orchestrator/hooks/b.hook", good+"ConditionPathExists=/etc/absent\n")
	write("etc/present", "")
	d, err := Discover(paths.Paths{Root: root}, ceilings)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Hooks) != 1 || d.Hooks[0].Name != "a.hook" || len(d.Skipped) != 1 || d.Skipped[0].Name != "b.hook" {
		t.Errorf("got %+v", d)
	}
}
