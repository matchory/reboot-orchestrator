package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

// cliRunner runs a RabbitMQ CLI tool and returns its output (stdout alone
// when it exits 0, stdout and stderr otherwise) and exit code; err is for a
// tool that could not run at all.
type cliRunner func(ctx context.Context, name string, args ...string) (out string, code int, err error)

// markerFile, in $STATE_DIRECTORY, says the node was in maintenance before
// the drain, so the restore leaves it there.
const markerFile = "was-in-maintenance"

// pollInterval is how often the restore asks whether the node runs.
var pollInterval = 5 * time.Second

// The CLI documents only zero and non-zero exit codes, so a non-zero quorum
// check means "critical" only once check_running has shown the node answers.
func check(ctx context.Context, cli cliRunner) (int, string) {
	if code, reason := nodeRunning(ctx, cli); code != hookexit.Pass {
		return code, reason
	}
	out, code, err := cli(ctx, "rabbitmq-queues", "-q", "check_if_node_is_quorum_critical")
	if err != nil {
		return hookexit.Fail, "rabbitmq: " + err.Error()
	}
	if code == 0 {
		return hookexit.Pass, ""
	}
	if qs := criticalQueues(out); len(qs) > 0 {
		return hookexit.TempFail, "quorum critical: " + strings.Join(qs, ", ")
	}
	return hookexit.TempFail, "quorum critical"
}

func nodeRunning(ctx context.Context, cli cliRunner) (int, string) {
	out, code, err := cli(ctx, "rabbitmq-diagnostics", "-q", "check_running")
	if err != nil {
		return hookexit.Fail, "rabbitmq: " + err.Error()
	}
	if code != 0 {
		return hookexit.Fail, "rabbitmq: node not running: " + firstLine(out)
	}
	return hookexit.Pass, ""
}

// criticalQueues reads the queue names the check lists after its header,
// one per line, the name first.
func criticalQueues(out string) []string {
	_, list, ok := strings.Cut(out, "\n\n")
	if !ok {
		return nil
	}
	var qs []string
	for _, l := range strings.Split(list, "\n") {
		if f := strings.Fields(l); len(f) > 0 {
			qs = append(qs, f[0])
		}
	}
	return qs
}

func underMaintenance(ctx context.Context, cli cliRunner) (bool, error) {
	out, code, err := cli(ctx, "rabbitmq-diagnostics", "-q", "status", "--formatter", "json")
	if err != nil {
		return false, err
	}
	if code != 0 {
		return false, errors.New("status: " + firstLine(out))
	}
	var st struct {
		UnderMaintenance *bool `json:"is_under_maintenance"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		return false, fmt.Errorf("status: %v", err)
	}
	if st.UnderMaintenance == nil {
		return false, errors.New("status has no is_under_maintenance")
	}
	return *st.UnderMaintenance, nil
}

func drain(ctx context.Context, cli cliRunner, stateDir string) (int, string) {
	in, err := underMaintenance(ctx, cli)
	if err != nil {
		return hookexit.Fail, "rabbitmq: " + err.Error()
	}
	if in {
		if err := os.WriteFile(filepath.Join(stateDir, markerFile), nil, 0o644); err != nil {
			return hookexit.Fail, "recording maintenance mode: " + err.Error()
		}
		return hookexit.Pass, ""
	}
	// A marker left from a cycle whose restore never finished is not an
	// operator's hold: this drain is ours, so its restore must revive.
	if err := os.Remove(filepath.Join(stateDir, markerFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return hookexit.Fail, "clearing the maintenance marker: " + err.Error()
	}
	out, code, err := cli(ctx, "rabbitmq-upgrade", "-q", "drain")
	if err != nil {
		return hookexit.Fail, "rabbitmq: " + err.Error()
	}
	if code != 0 {
		return hookexit.Fail, "rabbitmq: drain: " + firstLine(out)
	}
	return hookexit.Pass, ""
}

// restore waits for the node, then revives it unless it is not in
// maintenance (a restart ends it) or an operator had put it there.
func restore(ctx context.Context, cli cliRunner, stateDir string, timeout time.Duration) (int, string) {
	deadline := time.Now().Add(timeout)
	for {
		code, reason := nodeRunning(ctx, cli)
		if code == hookexit.Pass {
			break
		}
		if time.Now().Add(pollInterval).After(deadline) {
			return hookexit.Fail, fmt.Sprintf("rabbitmq: node not running after %s: %s", timeout, reason)
		}
		select {
		case <-ctx.Done():
			return hookexit.Fail, "rabbitmq: " + ctx.Err().Error()
		case <-time.After(pollInterval):
		}
	}
	marker := filepath.Join(stateDir, markerFile)
	_, err := os.Stat(marker)
	manual := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return hookexit.Fail, "reading the maintenance marker: " + err.Error()
	}
	in, err := underMaintenance(ctx, cli)
	if err != nil {
		return hookexit.Fail, "rabbitmq: " + err.Error()
	}
	if in && !manual {
		out, code, err := cli(ctx, "rabbitmq-upgrade", "-q", "revive")
		if err != nil {
			return hookexit.Fail, "rabbitmq: " + err.Error()
		}
		if code != 0 {
			return hookexit.Fail, "rabbitmq: revive: " + firstLine(out)
		}
	}
	if err := os.Remove(marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return hookexit.Fail, "removing the maintenance marker: " + err.Error()
	}
	return hookexit.Pass, ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if l, _, ok := strings.Cut(s, "\n"); ok {
		return l
	}
	return s
}
