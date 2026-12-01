package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeCLI answers RabbitMQ CLI calls from a script keyed by "name args...".
// A key with several answers hands them out in turn; the last one repeats.
type fakeCLI struct {
	answers map[string][]answer
	calls   []string
}

type answer struct {
	out  string
	code int
	err  error
}

func (f *fakeCLI) run(_ context.Context, name string, args ...string) (string, int, error) {
	key := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, key)
	as := f.answers[key]
	if len(as) == 0 {
		return "", 0, errors.New("unexpected call " + key)
	}
	a := as[0]
	if len(as) > 1 {
		f.answers[key] = as[1:]
	}
	return a.out, a.code, a.err
}

const (
	running  = "rabbitmq-diagnostics -q check_running"
	critical = "rabbitmq-queues -q check_if_node_is_quorum_critical"
	status   = "rabbitmq-diagnostics -q status --formatter json"
	drainCmd = "rabbitmq-upgrade -q drain"
	revive   = "rabbitmq-upgrade -q revive"
)

func inMaintenance(b bool) answer {
	if b {
		return answer{out: `{"pid":1,"is_under_maintenance":true}`}
	}
	return answer{out: `{"pid":1,"is_under_maintenance":false}`}
}

func do(t *testing.T, cli *fakeCLI, stateDir string, args ...string) (int, string) {
	t.Helper()
	var stderr bytes.Buffer
	env := map[string]string{"STATE_DIRECTORY": stateDir, "RABBITMQ_START_TIMEOUT": "1s"}
	code := run(t.Context(), args, func(k string) string { return env[k] }, cli.run, &stderr)
	return code, strings.TrimSpace(stderr.String())
}

func TestCheckNotCriticalPasses(t *testing.T) {
	cli := &fakeCLI{answers: map[string][]answer{running: {{}}, critical: {{}}}}
	if code, reason := do(t, cli, t.TempDir(), "check"); code != 0 {
		t.Fatalf("got %d %q", code, reason)
	}
}

func TestCheckCriticalDefers(t *testing.T) {
	out := "Error:\nThe following queues have minimum online quorum (queues that would lose their quorum if the target node is shut down)\n\norders /\npayments /\n"
	cli := &fakeCLI{answers: map[string][]answer{running: {{}}, critical: {{out: out, code: 69}}}}
	code, reason := do(t, cli, t.TempDir(), "check")
	if code != 75 || reason != "quorum critical: orders, payments" {
		t.Fatalf("got %d %q", code, reason)
	}
}

func TestCheckCannotRunFails(t *testing.T) {
	for _, a := range []answer{{code: 69}, {err: errors.New("exec: no such file")}} {
		cli := &fakeCLI{answers: map[string][]answer{running: {a}}}
		code, reason := do(t, cli, t.TempDir(), "check")
		if code != 1 || !strings.HasPrefix(reason, "rabbitmq: ") {
			t.Fatalf("got %d %q", code, reason)
		}
		if slices.Contains(cli.calls, critical) {
			t.Fatal("ran the quorum check against a node that is not running")
		}
	}
}

func TestDrainRunsUpgradeDrain(t *testing.T) {
	cli := &fakeCLI{answers: map[string][]answer{status: {inMaintenance(false)}, drainCmd: {{}}}}
	dir := t.TempDir()
	if code, reason := do(t, cli, dir, "drain"); code != 0 {
		t.Fatalf("got %d %q", code, reason)
	}
	if !slices.Contains(cli.calls, drainCmd) {
		t.Fatalf("calls %v", cli.calls)
	}
	if _, err := os.Stat(filepath.Join(dir, markerFile)); err == nil {
		t.Fatal("marker written for a drain this hook did")
	}
}

func TestDrainAlreadyInMaintenanceRecords(t *testing.T) {
	cli := &fakeCLI{answers: map[string][]answer{status: {inMaintenance(true)}}}
	dir := t.TempDir()
	if code, reason := do(t, cli, dir, "drain"); code != 0 {
		t.Fatalf("got %d %q", code, reason)
	}
	if slices.Contains(cli.calls, drainCmd) {
		t.Fatal("drained a node already in maintenance")
	}
	if _, err := os.Stat(filepath.Join(dir, markerFile)); err != nil {
		t.Fatal(err)
	}
}

func TestDrainFails(t *testing.T) {
	cli := &fakeCLI{answers: map[string][]answer{status: {inMaintenance(false)}, drainCmd: {{out: "boom", code: 70}}}}
	if code, _ := do(t, cli, t.TempDir(), "drain"); code != 1 {
		t.Fatalf("got %d", code)
	}
}

func TestStatusWithoutMaintenanceFieldFails(t *testing.T) {
	cli := &fakeCLI{answers: map[string][]answer{status: {{out: `{"pid":1}`}}}}
	code, reason := do(t, cli, t.TempDir(), "drain")
	if code != 1 || !strings.Contains(reason, "is_under_maintenance") {
		t.Fatalf("got %d %q", code, reason)
	}
}

func TestRestoreWaitsThenRevives(t *testing.T) {
	pollInterval = time.Millisecond
	cli := &fakeCLI{answers: map[string][]answer{
		running: {{code: 69}, {code: 69}, {}},
		status:  {inMaintenance(true)},
		revive:  {{}},
	}}
	if code, reason := do(t, cli, t.TempDir(), "restore"); code != 0 {
		t.Fatalf("got %d %q", code, reason)
	}
	if !slices.Contains(cli.calls, revive) {
		t.Fatalf("calls %v", cli.calls)
	}
}

func TestRestoreTimesOut(t *testing.T) {
	pollInterval = 10 * time.Millisecond
	cli := &fakeCLI{answers: map[string][]answer{running: {{code: 69}}}}
	code, reason := do(t, cli, t.TempDir(), "restore")
	if code != 1 || !strings.Contains(reason, "not running after 1s") {
		t.Fatalf("got %d %q", code, reason)
	}
}

func TestRestoreLeavesManualMaintenance(t *testing.T) {
	pollInterval = time.Millisecond
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, markerFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cli := &fakeCLI{answers: map[string][]answer{running: {{}}, status: {inMaintenance(true)}}}
	if code, reason := do(t, cli, dir, "restore"); code != 0 {
		t.Fatalf("got %d %q", code, reason)
	}
	if slices.Contains(cli.calls, revive) {
		t.Fatal("revived a node an operator had drained")
	}
	if _, err := os.Stat(filepath.Join(dir, markerFile)); err == nil {
		t.Fatal("marker left behind")
	}
}

func TestRestoreIdempotent(t *testing.T) {
	pollInterval = time.Millisecond
	cli := &fakeCLI{answers: map[string][]answer{running: {{}}, status: {inMaintenance(false)}}}
	if code, reason := do(t, cli, t.TempDir(), "restore"); code != 0 {
		t.Fatalf("got %d %q", code, reason)
	}
	if slices.Contains(cli.calls, revive) {
		t.Fatal("revived a node not in maintenance")
	}
}

func TestUnknownAction(t *testing.T) {
	if code, _ := do(t, &fakeCLI{}, t.TempDir(), "nonsense"); code != 1 {
		t.Fatalf("got %d", code)
	}
}

func TestDrainClearsStaleMarker(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, markerFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cli := &fakeCLI{answers: map[string][]answer{status: {inMaintenance(false)}, drainCmd: {{}}}}
	if code, reason := do(t, cli, dir, "drain"); code != 0 {
		t.Fatalf("got %d %q", code, reason)
	}
	if _, err := os.Stat(filepath.Join(dir, markerFile)); err == nil {
		t.Fatal("a stale marker survived a drain this hook did; the restore would leave the node in maintenance")
	}
}

func TestRunCommandKeepsStderrOutOfSuccess(t *testing.T) {
	out, code, err := runCommand(t.Context(), "/bin/sh", "-c", `echo warning >&2; echo '{"is_under_maintenance":false}'`)
	if err != nil || code != 0 || out != "{\"is_under_maintenance\":false}\n" {
		t.Fatalf("%q %d %v", out, code, err)
	}
	out, code, err = runCommand(t.Context(), "/bin/sh", "-c", `echo partial; echo broken >&2; exit 69`)
	if err != nil || code != 69 || out != "partial\nbroken\n" {
		t.Fatalf("%q %d %v", out, code, err)
	}
}
