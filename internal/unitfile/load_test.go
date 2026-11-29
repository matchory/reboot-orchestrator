package unitfile

import (
	"errors"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func mf(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

var dirs = []string{"/etc/units", "/usr/lib/units"}

func TestLoadPriority(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/units/a.hook":           mf("[Hook]\nX=etc\n"),
		"usr/lib/units/a.hook":       mf("[Hook]\nX=lib\n"),
		"etc/units/a.hook.d/10.conf": mf("[Hook]\nY=1\n"),
	}
	f, err := Load("a.hook", dirs, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := f.Last("Hook", "X"); v != "etc" {
		t.Errorf("X = %q", v)
	}
	want := []string{"/etc/units/a.hook", "/etc/units/a.hook.d/10.conf"}
	if !reflect.DeepEqual(f.Sources, want) {
		t.Errorf("Sources = %v", f.Sources)
	}
}

func TestLoadDropinsAllDirs(t *testing.T) {
	fsys := fstest.MapFS{
		"usr/lib/units/a.hook":           mf("[Hook]\nX=main\n"),
		"usr/lib/units/a.hook.d/10.conf": mf("[Hook]\nX=ten\n"),
		"etc/units/a.hook.d/20.conf":     mf("[Hook]\nX=twenty\n"),
	}
	f, err := Load("a.hook", dirs, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Values("Hook", "X"); !reflect.DeepEqual(got, []string{"main", "ten", "twenty"}) {
		t.Errorf("X = %v", got)
	}
}

func TestLoadDropinHiding(t *testing.T) {
	fsys := fstest.MapFS{
		"usr/lib/units/a.hook":           mf("[Hook]\n"),
		"usr/lib/units/a.hook.d/10.conf": mf("[Hook]\nX=lib\n"),
		"etc/units/a.hook.d/10.conf":     mf("[Hook]\nX=etc\n"),
	}
	f, err := Load("a.hook", dirs, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Values("Hook", "X"); !reflect.DeepEqual(got, []string{"etc"}) {
		t.Errorf("X = %v", got)
	}
}

func TestLoadMaskedDevNull(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/units/a.hook":     &fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte("/dev/null")},
		"usr/lib/units/a.hook": mf("[Hook]\nX=lib\n"),
	}
	f, err := Load("a.hook", dirs, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Masked || len(f.Assignments) != 0 {
		t.Errorf("masked=%v assignments=%v", f.Masked, f.Assignments)
	}
}

func TestLoadMaskedEmpty(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/units/a.hook":     mf(""),
		"usr/lib/units/a.hook": mf("[Hook]\nX=lib\n"),
	}
	f, err := Load("a.hook", dirs, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Masked || len(f.Assignments) != 0 {
		t.Errorf("masked=%v assignments=%v", f.Masked, f.Assignments)
	}
}

func TestLoadNotExist(t *testing.T) {
	_, err := Load("a.hook", dirs, fstest.MapFS{})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadParseError(t *testing.T) {
	fsys := fstest.MapFS{"etc/units/a.hook": mf("[Hook]\nbad\n")}
	if _, err := Load("a.hook", dirs, fsys); err == nil {
		t.Fatal("want error")
	}
}

func TestValuesEmptyResets(t *testing.T) {
	f := &File{Assignments: []Assignment{
		{Section: "S", Key: "After", Value: "a"},
		{Section: "S", Key: "After", Value: ""},
		{Section: "S", Key: "After", Value: "b"},
	}}
	if got := f.Values("S", "After"); !reflect.DeepEqual(got, []string{"b"}) {
		t.Errorf("got %v", got)
	}
	if v, ok := f.Last("S", "After"); !ok || v != "b" {
		t.Errorf("Last = %q %v", v, ok)
	}
	if _, ok := f.Last("S", "Nope"); ok {
		t.Error("Last found missing key")
	}
}

func TestListSorted(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/units/b.hook":     mf(""),
		"usr/lib/units/a.hook": mf(""),
		"usr/lib/units/b.hook": mf(""),
		"usr/lib/units/c.txt":  mf(""),
	}
	got, err := List(dirs, ".hook", fsys)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.hook", "b.hook"}; !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestLoadDropinsConfigOrder(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/cfg/conf.d/50.conf":     mf("[C]\nX=etc50\n"),
		"usr/lib/cfg/conf.d/10.conf": mf("[C]\nX=lib10\n"),
		"usr/lib/cfg/conf.d/50.conf": mf("[C]\nX=lib50\n"),
		"etc/cfg/base.conf":          mf("[C]\nX=base\n"),
	}
	f, err := LoadDropins("/etc/cfg/base.conf", []string{"/etc/cfg/conf.d", "/usr/lib/cfg/conf.d"}, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Values("C", "X"); !reflect.DeepEqual(got, []string{"base", "lib10", "etc50"}) {
		t.Errorf("X = %v", got)
	}
}

func TestLoadDropinsBaseAbsent(t *testing.T) {
	fsys := fstest.MapFS{"etc/cfg/conf.d/10.conf": mf("[C]\nX=1\n")}
	f, err := LoadDropins("/etc/cfg/base.conf", []string{"/etc/cfg/conf.d"}, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Values("C", "X"); !reflect.DeepEqual(got, []string{"1"}) {
		t.Errorf("X = %v", got)
	}
}

func TestLoadMaskedIgnoresDropins(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/units/a.hook":           mf(""),
		"etc/units/a.hook.d/10.conf": mf("[Hook]\nX=1\n"),
	}
	f, err := Load("a.hook", dirs, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Masked || len(f.Assignments) != 0 {
		t.Errorf("masked=%v assignments=%v", f.Masked, f.Assignments)
	}
}

func TestLoadMaskedDropin(t *testing.T) {
	for name, mask := range map[string]*fstest.MapFile{
		"empty":    mf(""),
		"dev-null": {Mode: fs.ModeSymlink, Data: []byte("/dev/null")},
	} {
		t.Run(name, func(t *testing.T) {
			fsys := fstest.MapFS{
				"usr/lib/units/a.hook":           mf("[Hook]\nX=main\n"),
				"usr/lib/units/a.hook.d/10.conf": mf("[Hook]\nX=lib\n"),
				"etc/units/a.hook.d/10.conf":     mask,
			}
			f, err := Load("a.hook", dirs, fsys)
			if err != nil {
				t.Fatal(err)
			}
			if got := f.Values("Hook", "X"); !reflect.DeepEqual(got, []string{"main"}) {
				t.Errorf("X = %v", got)
			}
			if f.Masked {
				t.Error("unit masked by a drop-in mask")
			}
		})
	}
}

func TestLoadDanglingSymlinkFailsClosed(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/units/a.hook":     &fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte("/nowhere")},
		"usr/lib/units/a.hook": mf("[Hook]\nX=lib\n"),
	}
	_, err := Load("a.hook", dirs, fsys)
	if err == nil || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "/etc/units/a.hook") {
		t.Fatalf("err = %v", err)
	}
}
