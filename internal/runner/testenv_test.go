package runner

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/clock"
	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/state"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
	"github.com/matchory/reboot-orchestrator/internal/sysd/fake"
)

const (
	textfileDir = "/var/lib/node_exporter/textfile"
	bootID      = "0b3c5f0e-6a9d-4c1e-9f7a-2d4b8e1c3a50"
)

type env struct {
	t     *testing.T
	p     paths.Paths
	sys   *fake.Systemd
	wrap  sysd.Systemd // replaces sys in the runner when set
	clock *sleepClock
	out   bytes.Buffer
	fleet FleetLocker
	log   bytes.Buffer
}

// sleepClock lets a test change the world while the runner waits to retry.
type sleepClock struct {
	*clock.Fake
	onSleep func(n int)
}

func (c *sleepClock) Sleep(ctx context.Context, d time.Duration) error {
	err := c.Fake.Sleep(ctx, d)
	if c.onSleep != nil {
		c.onSleep(len(c.Sleeps))
	}
	return err
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{
		t:     t,
		p:     paths.Paths{Root: t.TempDir()},
		sys:   &fake.Systemd{},
		clock: &sleepClock{Fake: &clock.Fake{T: time.Date(2026, 1, 2, 1, 30, 0, 0, time.UTC)}},
	}
	e.config("[Reboot]\nMaintenanceWindow=01:00 3h\n[Metrics]\nTextfileDirectory=" + textfileDir + "\n")
	e.write("/run/reboot-required", "")
	e.write(e.p.BootIDFile(), bootID+"\n")
	if err := os.MkdirAll(e.p.Abs(textfileDir), 0o755); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) write(logical, content string) {
	e.t.Helper()
	path := e.p.Abs(logical)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) config(body string) { e.write(e.p.ConfigFile(), body) }

func (e *env) hook(name, body string) { e.write("/etc/reboot-orchestrator/hooks/"+name, body) }

func (e *env) store() *state.Store { return &state.Store{Dir: e.p.Abs(e.p.StateDir())} }

func (e *env) runner() *Runner {
	r := &Runner{Paths: e.p, Sys: e.sys, Clock: e.clock, Log: slog.New(slog.NewTextHandler(&e.log, nil)), FleetLock: e.fleet}
	if e.wrap != nil {
		r.Sys = e.wrap
	}
	return r
}

func (e *env) run(o Options) Report {
	e.t.Helper()
	if o.Out == nil {
		o.Out = &e.out
	}
	return e.runner().Run(context.Background(), o)
}

// metric returns the sample line of the named metric, or "" if absent.
func (e *env) metric(name string) string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.p.Abs(textfileDir), runMetricsFile))
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if l == name || strings.HasPrefix(l, name+" ") || strings.HasPrefix(l, name+"{") {
			return l
		}
	}
	return ""
}

func (e *env) counter() int {
	e.t.Helper()
	n, err := e.store().ConsecutiveUnsuccessful()
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) calls(prefix string) []string {
	var out []string
	for _, c := range e.sys.CallLog() {
		if strings.HasPrefix(c, prefix) {
			out = append(out, c)
		}
	}
	return out
}
