package generator

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/matchory/reboot-orchestrator/internal/paths"
)

const dropinRel = "reboot-orchestrator.timer.d/50-maintenance-window.conf"

func run(t *testing.T, conf string) (string, string) {
	t.Helper()
	root, out := t.TempDir(), t.TempDir()
	if conf != "" {
		dir := filepath.Join(root, "etc/reboot-orchestrator/reboot-orchestrator.conf.d")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "10.conf"), []byte(conf), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := Generate(paths.Paths{Root: root}, out); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(out, dropinRel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b), out
}

func TestGenerateDefault(t *testing.T) {
	got, out := run(t, "")
	// 3h minus the cutoff (30min drain + 40s delay) minus 5min preconditions.
	if want := "[Timer]\nOnCalendar=\nOnCalendar=*-*-* 01:00:00 UTC\nRandomizedDelaySec=8660\nAccuracySec=1s\n"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	fi, err := os.Stat(filepath.Join(out, dropinRel))
	if err != nil {
		t.Fatal(err)
	}
	di, err := os.Stat(filepath.Join(out, "reboot-orchestrator.timer.d"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o644 || di.Mode().Perm() != 0o755 {
		t.Errorf("modes %v %v", fi.Mode().Perm(), di.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Join(out, "reboot-orchestrator.timer.d"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("leftover files: %v", entries)
	}
}

func TestGenerateTwoWindowsTZ(t *testing.T) {
	got, _ := run(t, "[Reboot]\nMaintenanceWindow=Mon..Fri 23:00 4h\nMaintenanceWindow=Sat,Sun 02:00 6h\nTimeZone=Europe/Berlin\n")
	want := "[Timer]\nOnCalendar=\nOnCalendar=Mon..Fri *-*-* 23:00:00 Europe/Berlin\nOnCalendar=Sat,Sun *-*-* 02:00:00 Europe/Berlin\nRandomizedDelaySec=12260\nAccuracySec=1s\n"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestGenerateExplicitDelay(t *testing.T) {
	got, _ := run(t, "[Reboot]\nRandomizedDelaySec=15m\n")
	if want := "[Timer]\nOnCalendar=\nOnCalendar=*-*-* 01:00:00 UTC\nRandomizedDelaySec=900\nAccuracySec=1s\n"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestGenerateInvalidFallsBack(t *testing.T) {
	got, _ := run(t, "[Reboot]\nBogusKey=1\n")
	if want := "[Timer]\nOnCalendar=\nOnCalendar=*-*-* 00:00:00 UTC\nRandomizedDelaySec=0\nAccuracySec=1s\n"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestGenerateUnusableNormalDir(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(f, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Generate(paths.Paths{Root: t.TempDir()}, f); err == nil {
		t.Error("want error")
	}
}

func TestGenerateSubSecondDelayRoundsUp(t *testing.T) {
	got, _ := run(t, "[Reboot]\nRandomizedDelaySec=1500ms\n")
	if want := "[Timer]\nOnCalendar=\nOnCalendar=*-*-* 01:00:00 UTC\nRandomizedDelaySec=2\nAccuracySec=1s\n"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestGenerateDefaultDelayLeavesRoomForPreconditions(t *testing.T) {
	got, _ := run(t, "[Reboot]\nMaintenanceWindow=01:00 1h\nCutoffSec=10min\n[Timeouts]\nPreconditionSec=15min\n")
	if want := "[Timer]\nOnCalendar=\nOnCalendar=*-*-* 01:00:00 UTC\nRandomizedDelaySec=2100\nAccuracySec=1s\n"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	got, _ = run(t, "[Reboot]\nMaintenanceWindow=01:00 30min\nCutoffSec=26min\n")
	if want := "[Timer]\nOnCalendar=\nOnCalendar=*-*-* 01:00:00 UTC\nRandomizedDelaySec=0\nAccuracySec=1s\n"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestGenerateDirModeIndependentOfUmask(t *testing.T) {
	out := t.TempDir()
	dir := filepath.Join(out, "reboot-orchestrator.timer.d")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Generate(paths.Paths{Root: t.TempDir()}, out); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o755 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
}
