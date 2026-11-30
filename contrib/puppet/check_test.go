package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

var now = time.Unix(1764460800+600, 0)

func summaryYAML(lastRun int64, failed, failedToRestart, failure int) string {
	return "---\nresources:\n  failed: " + strconv.Itoa(failed) +
		"\n  failed_to_restart: " + strconv.Itoa(failedToRestart) +
		"\ntime:\n  last_run: " + strconv.Itoa(int(lastRun)) +
		"\nevents:\n  failure: " + strconv.Itoa(failure) + "\n"
}

func put(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	cleanRun = 1764460800
	stateDir = "opt/puppetlabs/puppet/cache/state/"
)

func TestFreshCleanRunPasses(t *testing.T) {
	root := t.TempDir()
	put(t, root, stateDir+"last_run_summary.yaml", summaryYAML(cleanRun, 0, 0, 0))
	if code, reason := check(root, now, 2*time.Hour); code != 0 || reason != "" {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestRunInProgressDefers(t *testing.T) {
	for _, lock := range []string{
		"opt/puppetlabs/puppet/cache/state/agent_catalog_run.lock",
		"var/cache/puppet/state/agent_catalog_run.lock",
	} {
		t.Run(lock, func(t *testing.T) {
			root := t.TempDir()
			put(t, root, lock, "")
			put(t, root, stateDir+"last_run_summary.yaml", summaryYAML(cleanRun, 1, 0, 0))
			code, reason := check(root, now, 2*time.Hour)
			if code != 75 || reason != "puppet run in progress" {
				t.Errorf("got %d, %q", code, reason)
			}
		})
	}
}

func TestNoSummaryBlocks(t *testing.T) {
	code, reason := check(t.TempDir(), now, 2*time.Hour)
	if code != 1 || reason != "no puppet last_run_summary.yaml" {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestFirstExistingSummaryWins(t *testing.T) {
	root := t.TempDir()
	put(t, root, "opt/puppetlabs/puppet/public/last_run_summary.yaml", summaryYAML(cleanRun, 0, 0, 0))
	put(t, root, "var/cache/puppet/state/last_run_summary.yaml", summaryYAML(cleanRun, 1, 0, 0))
	if code, reason := check(root, now, 2*time.Hour); code != 0 {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestStaleRunBlocks(t *testing.T) {
	root := t.TempDir()
	stale := now.Add(-2*time.Hour - time.Minute).Unix()
	put(t, root, stateDir+"last_run_summary.yaml", summaryYAML(stale, 0, 0, 0))
	code, reason := check(root, now, 2*time.Hour)
	if code != 1 || reason != "puppet last run was 2h1m0s ago (more than 2h0m0s)" {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestFailuresBlock(t *testing.T) {
	tests := map[string][3]int{
		"failed":            {1, 0, 0},
		"failed_to_restart": {0, 2, 0},
		"event failure":     {0, 0, 1},
	}
	for name, n := range tests {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			put(t, root, stateDir+"last_run_summary.yaml", summaryYAML(cleanRun, n[0], n[1], n[2]))
			code, reason := check(root, now, 2*time.Hour)
			if code != 1 || reason != "puppet last run had failures" {
				t.Errorf("got %d, %q", code, reason)
			}
		})
	}
}

func TestSummaryWithoutSectionsBlocks(t *testing.T) {
	root := t.TempDir()
	put(t, root, stateDir+"last_run_summary.yaml", "---\nversion:\n  puppet: 8.10.0\ntime:\n  last_run: 1764460800\n")
	code, reason := check(root, now, 2*time.Hour)
	if code != 1 || !strings.HasPrefix(reason, "puppet last_run_summary.yaml: ") {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestFutureLastRunWithinSkewPasses(t *testing.T) {
	root := t.TempDir()
	put(t, root, stateDir+"last_run_summary.yaml", summaryYAML(now.Add(5*time.Minute).Unix(), 0, 0, 0))
	if code, reason := check(root, now, 2*time.Hour); code != 0 {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestFutureLastRunBeyondSkewBlocks(t *testing.T) {
	root := t.TempDir()
	put(t, root, stateDir+"last_run_summary.yaml", summaryYAML(now.Add(5*time.Minute+time.Second).Unix(), 0, 0, 0))
	code, reason := check(root, now, 2*time.Hour)
	if code != 1 || reason != "puppet last_run is more than 5m0s in the future" {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestSummaryPathIsDirectoryBlocks(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, stateDir, "last_run_summary.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, reason := check(root, now, 2*time.Hour)
	if code != 1 || !strings.HasPrefix(reason, "puppet last_run_summary.yaml: ") {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestStatErrorBlocks(t *testing.T) {
	root := t.TempDir()
	put(t, root, "var", "a file where a directory should be")
	code, reason := check(root, now, 2*time.Hour)
	if code != 1 || !strings.Contains(reason, "var/cache/puppet") {
		t.Errorf("got %d, %q", code, reason)
	}
}
