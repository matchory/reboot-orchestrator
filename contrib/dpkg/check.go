package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

var lockFiles = []string{"lock-frontend", "lock"}

const upgradeService = "apt-daily-upgrade.service"

// check returns the hook's exit code and reason. root is the filesystem root
// /var/lib/dpkg hangs off; active lists the given units that are active or
// activating.
func check(ctx context.Context, root string, active func(context.Context, []string) ([]string, error)) (int, string) {
	dir := filepath.Join(root, "var/lib/dpkg")
	if code, reason := busy(ctx, dir, active); code != hookexit.Pass {
		return code, reason
	}
	code, reason := finished(dir)
	if code == hookexit.Pass {
		return code, reason
	}
	// An apt run that started after the first look leaves the same traces
	// as an interrupted one: look again before blaming dpkg.
	if c, r := busy(ctx, dir, active); c != hookexit.Pass {
		return c, r
	}
	return code, reason
}

// busy is TempFail while dpkg holds a lock or unattended-upgrades runs.
func busy(ctx context.Context, dir string, active func(context.Context, []string) ([]string, error)) (int, string) {
	for _, name := range lockFiles {
		held, err := lockHeld(filepath.Join(dir, name))
		if err != nil {
			return hookexit.Fail, fmt.Sprintf("dpkg %s: %v", name, err)
		}
		if held {
			return hookexit.TempFail, "dpkg is running"
		}
	}
	units, err := active(ctx, []string{upgradeService})
	if err != nil {
		return hookexit.Fail, "listing active units: " + err.Error()
	}
	if len(units) > 0 {
		return hookexit.TempFail, units[0] + " is running"
	}
	return hookexit.Pass, ""
}

// finished is Fail while dpkg's state shows an interrupted or unfinished run.
func finished(dir string) (int, string) {
	updates, err := os.ReadDir(filepath.Join(dir, "updates"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return hookexit.Fail, "dpkg updates: " + err.Error()
	}
	if len(updates) > 0 {
		return hookexit.Fail, "dpkg was interrupted; run dpkg --configure -a"
	}
	bad, err := unfinished(filepath.Join(dir, "status"))
	if err != nil {
		return hookexit.Fail, "dpkg status: " + err.Error()
	}
	if len(bad) == 0 {
		return hookexit.Pass, ""
	}
	reason := "dpkg left packages unfinished: " + strings.Join(bad[:min(3, len(bad))], ", ")
	if len(bad) > 3 {
		reason += fmt.Sprintf(" and %d more", len(bad)-3)
	}
	return hookexit.Fail, reason
}

// lockHeld asks whether another process holds path's lock, without taking it:
// taking it, even briefly, could make an apt run starting meanwhile fail.
func lockHeld(path string) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	lk := syscall.Flock_t{Type: syscall.F_WRLCK}
	if err := syscall.FcntlFlock(f.Fd(), syscall.F_GETLK, &lk); err != nil {
		return false, err
	}
	return lk.Type != syscall.F_UNLCK, nil
}

// unfinished lists the packages, as "name (state)", that dpkg left in a state
// a reboot should not meet: anything but installed, not-installed or
// config-files, or flagged reinstreq.
func unfinished(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var bad []string
	var pkg string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "Package: "); ok {
			pkg = v
			continue
		}
		v, ok := strings.CutPrefix(line, "Status: ")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) != 3 {
			return nil, fmt.Errorf("package %s: malformed status %q", pkg, v)
		}
		switch {
		case f[1] == "reinstreq":
			bad = append(bad, pkg+" (reinstreq)")
		case f[2] != "installed" && f[2] != "not-installed" && f[2] != "config-files":
			bad = append(bad, pkg+" ("+f[2]+")")
		}
	}
	return bad, sc.Err()
}
