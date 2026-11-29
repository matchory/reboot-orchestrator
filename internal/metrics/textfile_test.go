package metrics

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteTextfileFormat(t *testing.T) {
	dir := t.TempDir()
	fams := []Family{
		{Name: "reboot_orchestrator_last_outcome", Help: "Last outcome.", Samples: []Sample{
			{Name: "reboot_orchestrator_last_outcome", Labels: [][2]string{{"outcome", "failed"}, {"reason", "a\"b\nc\\d"}}, Value: 1},
		}},
		{Name: "reboot_orchestrator_paused", Help: "Paused (0/1).", Samples: []Sample{
			{Name: "reboot_orchestrator_paused", Value: 0},
		}},
		{Name: "reboot_orchestrator_last_reboot_timestamp_seconds", Help: "When.", Samples: []Sample{
			{Name: "reboot_orchestrator_last_reboot_timestamp_seconds", Value: 1.7e9},
		}},
	}
	if err := WriteTextfile(dir, "ro.prom", fams); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "ro.prom"))
	if err != nil {
		t.Fatal(err)
	}
	want := `# HELP reboot_orchestrator_last_outcome Last outcome.
# TYPE reboot_orchestrator_last_outcome gauge
reboot_orchestrator_last_outcome{outcome="failed",reason="a\"b\nc\\d"} 1
# HELP reboot_orchestrator_paused Paused (0/1).
# TYPE reboot_orchestrator_paused gauge
reboot_orchestrator_paused 0
# HELP reboot_orchestrator_last_reboot_timestamp_seconds When.
# TYPE reboot_orchestrator_last_reboot_timestamp_seconds gauge
reboot_orchestrator_last_reboot_timestamp_seconds 1.7e+09
`
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	fi, _ := os.Stat(filepath.Join(dir, "ro.prom"))
	if fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
}

func TestWriteTextfileMissingDir(t *testing.T) {
	fams := []Family{{Name: "x", Help: "h"}}
	if err := WriteTextfile("", "ro.prom", fams); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "nope")
	if err := WriteTextfile(missing, "ro.prom", fams); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("created %s: %v", missing, err)
	}
}

func TestWriteTextfileAtomic(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		if err := WriteTextfile(dir, "ro.prom", []Family{{Name: "x", Help: "h"}}); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "ro.prom" {
		t.Fatalf("entries: %v", entries)
	}
}

func TestWriteTextfileRejectsInvalidInput(t *testing.T) {
	ok := Family{Name: "good_name", Help: "h", Samples: []Sample{{Name: "good_name", Labels: [][2]string{{"l", "v"}}}}}
	withSample := func(name string, labels [][2]string) Family {
		return Family{Name: "good_name", Help: "h", Samples: []Sample{{Name: name, Labels: labels}}}
	}
	cases := map[string]struct {
		file string
		fams []Family
	}{
		"file with separator": {"a/b.prom", []Family{ok}},
		"file dot":            {".", []Family{ok}},
		"file dotdot":         {"..", []Family{ok}},
		"file empty":          {"", []Family{ok}},
		"family name":         {"f.prom", []Family{{Name: "bad name", Help: "h"}}},
		"sample name":         {"f.prom", []Family{withSample("1bad", nil)}},
		"label name":          {"f.prom", []Family{withSample("good_name", [][2]string{{"bad-label", "v"}})}},
		"label with colon":    {"f.prom", []Family{withSample("good_name", [][2]string{{"a:b", "v"}})}},
	}
	for name, c := range cases {
		dir := t.TempDir()
		if err := WriteTextfile(dir, c.file, c.fams); err == nil {
			t.Errorf("%s: no error", name)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("%s: wrote %v", name, entries)
		}
	}
	if err := WriteTextfile(t.TempDir(), "f.prom", []Family{withSample("a:b_c", [][2]string{{"_l1", "v"}})}); err != nil {
		t.Fatal(err)
	}
}
