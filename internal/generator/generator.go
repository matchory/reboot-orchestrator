// Package generator renders the systemd timer drop-in for the maintenance windows.
package generator

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/window"
)

// The empty OnCalendar= resets any trigger the base timer carries.
const fallback = "[Timer]\nOnCalendar=\nOnCalendar=*-*-* 00:00:00 UTC\nRandomizedDelaySec=0\n"

// Generate writes the timer drop-in into normalDir. Invalid configuration
// yields a fallback drop-in and no error: a generator must never fail boot.
func Generate(p paths.Paths, normalDir string) error {
	content, err := render(p)
	if err != nil {
		fmt.Fprintln(os.Stderr, "reboot-orchestrator-generator: invalid configuration, using fallback timer:", err)
		content = fallback
	}
	dir := filepath.Join(normalDir, "reboot-orchestrator.timer.d")
	if err := writeAtomic(dir, "50-maintenance-window.conf", content); err != nil {
		fmt.Fprintln(os.Stderr, "reboot-orchestrator-generator:", err)
		return err
	}
	return nil
}

func render(p paths.Paths) (string, error) {
	cfg, err := config.Load(p)
	if err != nil {
		return "", err
	}
	specs := make([]window.Spec, 0, len(cfg.MaintenanceWindows))
	var b strings.Builder
	b.WriteString("[Timer]\nOnCalendar=\n")
	for _, w := range cfg.MaintenanceWindows {
		s, err := window.Parse(w)
		if err != nil {
			return "", err
		}
		specs = append(specs, s)
		fmt.Fprintf(&b, "OnCalendar=%s\n", window.OnCalendar(s, cfg.TimeZone))
	}
	if len(specs) == 0 {
		return "", fmt.Errorf("no maintenance windows")
	}
	delay := window.DefaultRandomizedDelay(specs, cfg.CutoffDuration())
	if cfg.RandomizedDelay != nil {
		delay = *cfg.RandomizedDelay
	}
	fmt.Fprintf(&b, "RandomizedDelaySec=%d\n", int64((delay+time.Second-1)/time.Second))
	return b.String(), nil
}

func writeAtomic(dir, name, content string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+name+".tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}
