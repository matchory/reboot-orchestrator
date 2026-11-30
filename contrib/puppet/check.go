package main

import (
	"fmt"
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

// check returns the hook's exit code and the reason for it. root is the
// filesystem root the Puppet paths hang off.
func check(root string, now time.Time, maxAge time.Duration) (int, string) {
	for _, p := range lockPaths {
		if _, err := os.Stat(filepath.Join(root, p)); err == nil {
			return hookexit.TempFail, "puppet run in progress"
		}
	}
	var path string
	for _, p := range summaryPaths {
		if _, err := os.Stat(filepath.Join(root, p)); err == nil {
			path = filepath.Join(root, p)
			break
		}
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
	if age := now.Sub(time.Unix(s.LastRun, 0)); age > maxAge {
		return hookexit.Fail, fmt.Sprintf("puppet last run was %s ago (more than %s)", age, maxAge)
	}
	if s.Failed > 0 || s.FailedToRestart > 0 || s.Failure > 0 {
		return hookexit.Fail, "puppet last run had failures"
	}
	return hookexit.Pass, ""
}
