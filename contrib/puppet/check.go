package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

var lockPaths = []string{
	"opt/puppetlabs/puppet/cache/state/agent_catalog_run.lock",
	"var/cache/puppet/state/agent_catalog_run.lock",
}

var summaryPaths = []string{
	"opt/puppetlabs/puppet/public/last_run_summary.yaml",
	"opt/puppetlabs/puppet/cache/state/last_run_summary.yaml",
	"var/cache/puppet/public/last_run_summary.yaml",
	"var/cache/puppet/state/last_run_summary.yaml",
}

// maxClockSkew is how far in the future last_run may lie, so a small clock
// correction after the run does not block.
const maxClockSkew = 5 * time.Minute

// check returns the hook's exit code and the reason for it. root is the
// filesystem root the Puppet paths hang off.
func check(root string, now time.Time, maxAge time.Duration) (int, string) {
	lock, err := firstExisting(root, lockPaths)
	if err != nil {
		return hookexit.Fail, fmt.Sprintf("puppet lock: %v", err)
	}
	if lock != "" {
		return hookexit.TempFail, "puppet run in progress"
	}
	path, err := firstExisting(root, summaryPaths)
	if err != nil {
		return hookexit.Fail, fmt.Sprintf("puppet last_run_summary.yaml: %v", err)
	}
	if path == "" {
		return hookexit.Fail, "no puppet last_run_summary.yaml"
	}
	f, err := os.Open(path)
	if err != nil {
		return hookexit.Fail, fmt.Sprintf("puppet last_run_summary.yaml: %v", err)
	}
	defer f.Close()
	s, err := parseSummary(f)
	if err != nil {
		return hookexit.Fail, fmt.Sprintf("puppet last_run_summary.yaml: %v", err)
	}
	age := now.Sub(time.Unix(s.LastRun, 0))
	if age < -maxClockSkew {
		return hookexit.Fail, fmt.Sprintf("puppet last_run is more than %s in the future", maxClockSkew)
	}
	if age > maxAge {
		return hookexit.Fail, fmt.Sprintf("puppet last run was %s ago (more than %s)", age, maxAge)
	}
	if s.Failed > 0 || s.FailedToRestart > 0 || s.Failure > 0 {
		return hookexit.Fail, "puppet last run had failures"
	}
	return hookexit.Pass, ""
}

// firstExisting returns the first of paths present under root, "" if none.
// An error other than absence (an unreadable directory, say) is returned, not
// skipped: a path that cannot be examined must not read as absent.
func firstExisting(root string, paths []string) (string, error) {
	for _, p := range paths {
		full := filepath.Join(root, p)
		_, err := os.Stat(full)
		if err == nil {
			return full, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return "", nil
}
