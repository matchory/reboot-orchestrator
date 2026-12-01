package examples

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/unitfile"
)

// fakeCLI is a directory of fake commands. Each call is logged to calls and
// answered from a/<key>/<n> ("<exit code>\n<output>"), the lowest n first;
// the last answer repeats. A call with no answer exits 99.
const fakeCLI = `#!/bin/sh
name=$(basename "$0")
echo "$name $*" >>"$FAKE/calls"
key=$(printf '%s' "$name $*" | tr ' /' '_%')
d="$FAKE/a/$key"
[ -d "$d" ] || { echo "unexpected call: $name $*" >&2; exit 99; }
f=$(ls "$d" | sort -n | head -n 1)
code=$(head -n 1 "$d/$f")
tail -n +2 "$d/$f"
[ "$(ls "$d" | wc -l)" -gt 1 ] && rm "$d/$f"
exit "$code"
`

type fake struct {
	t        *testing.T
	dir, bin string
	n        int
}

func newFake(t *testing.T, cmds ...string) *fake {
	t.Helper()
	f := &fake{t: t, dir: t.TempDir()}
	f.bin = filepath.Join(f.dir, "bin")
	if err := os.MkdirAll(f.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range cmds {
		if err := os.WriteFile(filepath.Join(f.bin, c), []byte(fakeCLI), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// answer queues one answer to the call argv.
func (f *fake) answer(code int, out string, argv ...string) {
	f.t.Helper()
	key := strings.NewReplacer(" ", "_", "/", "%").Replace(strings.Join(argv, " "))
	d := filepath.Join(f.dir, "a", key)
	if err := os.MkdirAll(d, 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.n++
	if err := os.WriteFile(filepath.Join(d, strconv.Itoa(f.n)), []byte(strconv.Itoa(code)+"\n"+out), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fake) calls() []string {
	b, _ := os.ReadFile(filepath.Join(f.dir, "calls"))
	return strings.FieldsFunc(string(b), func(r rune) bool { return r == '\n' })
}

func (f *fake) called(argv ...string) bool {
	return slices.Contains(f.calls(), strings.Join(argv, " "))
}

func (f *fake) count(argv ...string) int {
	n := 0
	for _, c := range f.calls() {
		if c == strings.Join(argv, " ") {
			n++
		}
	}
	return n
}

// run runs an example script with the fake commands first on PATH.
func (f *fake) run(script, mode, state string, env ...string) result {
	f.t.Helper()
	reasonFile := filepath.Join(f.t.TempDir(), "reason")
	cmd := exec.Command("sh", script, mode)
	cmd.Env = append([]string{
		"PATH=" + f.bin + ":" + os.Getenv("PATH"),
		"FAKE=" + f.dir,
		"STATE_DIRECTORY=" + state,
		"REBOOT_ORCHESTRATOR_REASON_FILE=" + reasonFile,
	}, env...)
	out, err := cmd.CombinedOutput()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		f.t.Fatalf("run %s: %v", script, err)
	}
	reason, _ := os.ReadFile(reasonFile)
	f.t.Logf("%s %s: exit %d\n%s", script, mode, code, out)
	return result{code, strings.TrimSpace(string(reason))}
}

// A drain example driven by one CLI: how it asks whether the node is drained
// already, drains, and restores, and how its restore waits for the service.
type cliDrain struct {
	name, script string
	cmds         []string
	drained      func(f *fake, yes bool) // queues the answer to "already drained?"
	up           func(f *fake)           // queues "the service answers"
	drain        []string
	restore      []string
	env          []string
}

var cliDrains = []cliDrain{
	{
		name: "Nomad", script: "nomad.sh", cmds: []string{"nomad"},
		drained: func(f *fake, yes bool) {
			v := "eligible"
			if yes {
				v = "ineligible"
			}
			f.answer(0, v+"\n", "nomad", "node", "status", "-self", "-t", "{{.SchedulingEligibility}}")
		},
		up:      func(f *fake) { f.answer(0, "ready\n", "nomad", "node", "status", "-self", "-t", "{{.Status}}") },
		drain:   []string{"nomad", "node", "drain", "-self", "-enable", "-yes", "-deadline", "25m"},
		restore: []string{"nomad", "node", "drain", "-self", "-disable", "-yes"},
	},
	{
		name: "Consul", script: "consul.sh", cmds: []string{"consul"},
		drained: func(f *fake, yes bool) {
			out := ""
			if yes {
				out = "Node:\n  Name: web-1\n  Reason: kernel upgrade\n"
			}
			f.answer(0, out, "consul", "maint")
		},
		up:      func(f *fake) { f.answer(0, "web-1 10.0.0.1:8301 alive\n", "consul", "members") },
		drain:   []string{"consul", "maint", "-enable", "-reason", "reboot-orchestrator"},
		restore: []string{"consul", "maint", "-disable"},
	},
	{
		name: "Pacemaker", script: "pacemaker.sh", cmds: []string{"pcs", "crm_standby", "crm_mon"},
		drained: func(f *fake, yes bool) {
			v := "off"
			if yes {
				v = "on"
			}
			f.answer(0, v+"\n", "crm_standby", "--query", "--quiet")
		},
		up:      func(f *fake) { f.answer(0, "Cluster Summary: …\n", "crm_mon", "-1") },
		drain:   []string{"pcs", "node", "standby", "--wait=600"},
		restore: []string{"pcs", "node", "unstandby", "--wait=600"},
	},
	{
		name: "Ceph", script: "ceph.sh", cmds: []string{"ceph"},
		drained: func(f *fake, yes bool) {
			flags := "flags sortbitwise,recovery_deletes"
			if yes {
				flags = "flags noout,sortbitwise,recovery_deletes"
			}
			f.answer(0, "epoch 42\n"+flags+"\n", "ceph", "osd", "dump")
		},
		up:      func(f *fake) { f.answer(0, "HEALTH_OK\n", "ceph", "health") },
		drain:   []string{"ceph", "osd", "set", "noout"},
		restore: []string{"ceph", "osd", "unset", "noout"},
	},
}

func each(t *testing.T, fn func(t *testing.T, d cliDrain)) {
	for _, d := range cliDrains {
		t.Run(d.name, func(t *testing.T) { fn(t, d) })
	}
}

func fastEnv(extra ...string) []string {
	return append([]string{"WAIT_POLL=0.05", "WAIT_TIMEOUT=1", "REBOOT_ORCHESTRATOR_RESTORE=after-boot"}, extra...)
}

func TestTier2Drain(t *testing.T) {
	each(t, func(t *testing.T, d cliDrain) {
		f := newFake(t, d.cmds...)
		d.drained(f, false)
		f.answer(0, "", d.drain...)
		state := t.TempDir()
		if r := f.run(d.script, "drain", state, fastEnv()...); r.code != 0 || !f.called(d.drain...) {
			t.Fatalf("%+v, calls %q", r, f.calls())
		}
		if entries, _ := os.ReadDir(state); len(entries) != 0 {
			t.Fatalf("marker written for a drain this hook did: %v", entries)
		}
	})
}

func TestTier2Restore(t *testing.T) {
	each(t, func(t *testing.T, d cliDrain) {
		f := newFake(t, d.cmds...)
		d.up(f)
		f.answer(0, "", d.restore...)
		if r := f.run(d.script, "restore", t.TempDir(), fastEnv()...); r.code != 0 || !f.called(d.restore...) {
			t.Fatalf("%+v, calls %q", r, f.calls())
		}
	})
}

func TestTier2RestoreIdempotent(t *testing.T) {
	each(t, func(t *testing.T, d cliDrain) {
		f := newFake(t, d.cmds...)
		d.up(f)
		f.answer(0, "", d.restore...)
		state := t.TempDir()
		for i := range 2 {
			if r := f.run(d.script, "restore", state, fastEnv()...); r.code != 0 {
				t.Fatalf("run %d: %+v", i, r)
			}
		}
	})
}

func TestTier2RestoreWaitsForService(t *testing.T) {
	each(t, func(t *testing.T, d cliDrain) {
		f := newFake(t, d.cmds...)
		// The service is down for good: the restore gives up, and never
		// restores into a service that isn't there.
		upCall := strings.Fields(map[string]string{
			"Nomad": "nomad node status -self -t {{.Status}}", "Consul": "consul members",
			"Pacemaker": "crm_mon -1", "Ceph": "ceph health",
		}[d.name])
		f.answer(1, "connection refused\n", upCall...)
		r := f.run(d.script, "restore", t.TempDir(), fastEnv()...)
		if r.code != 1 || !strings.Contains(r.reason, "not up") || f.called(d.restore...) {
			t.Fatalf("%+v, calls %q", r, f.calls())
		}
	})
}

// After an aborted attempt the runner may have just restarted the service,
// so the restore waits for it there too.
func TestTier2AbortedRestoreWaits(t *testing.T) {
	each(t, func(t *testing.T, d cliDrain) {
		f := newFake(t, d.cmds...)
		r := f.run(d.script, "restore", t.TempDir(), "WAIT_POLL=0.05", "WAIT_TIMEOUT=1", "REBOOT_ORCHESTRATOR_RESTORE=aborted")
		if r.code != 1 || !strings.Contains(r.reason, "not up") || f.called(d.restore...) {
			t.Fatalf("%+v, calls %q", r, f.calls())
		}
	})
}

func TestTier2LeavesOperatorDrain(t *testing.T) {
	each(t, func(t *testing.T, d cliDrain) {
		f := newFake(t, d.cmds...)
		d.drained(f, true)
		d.up(f)
		state := t.TempDir()
		if r := f.run(d.script, "drain", state, fastEnv()...); r.code != 0 || f.called(d.drain...) {
			t.Fatalf("drain %+v, calls %q", r, f.calls())
		}
		// A restore may run twice: an aborted attempt's, then the restore service's.
		for i := range 2 {
			if r := f.run(d.script, "restore", state, fastEnv()...); r.code != 0 || f.called(d.restore...) {
				t.Fatalf("restore %d %+v, calls %q: undid an operator's drain", i, r, f.calls())
			}
		}
	})
}

func TestTier2CLIFailureFails(t *testing.T) {
	each(t, func(t *testing.T, d cliDrain) {
		f := newFake(t, d.cmds...)
		d.drained(f, false)
		f.answer(1, "permission denied\n", d.drain...)
		if r := f.run(d.script, "drain", t.TempDir(), fastEnv()...); r.code != 1 || r.reason == "" {
			t.Fatalf("%+v", r)
		}
	})
}

func TestCephRestoreWaitsForHealthOK(t *testing.T) {
	f := newFake(t, "ceph")
	f.answer(0, "HEALTH_OK\n", "ceph", "health")
	f.answer(0, "HEALTH_WARN 3 pgs degraded\n", "ceph", "health")
	f.answer(0, "HEALTH_OK\n", "ceph", "health")
	f.answer(0, "", "ceph", "osd", "unset", "noout")
	if r := f.run("ceph.sh", "restore", t.TempDir(), fastEnv()...); r.code != 0 || f.count("ceph", "health") != 3 {
		t.Fatalf("%+v, calls %q", r, f.calls())
	}
}

func TestCephNotHealthyDefers(t *testing.T) {
	f := newFake(t, "ceph")
	f.answer(0, "HEALTH_WARN 3 pgs degraded\n", "ceph", "health")
	if r := f.run("ceph.sh", "check", t.TempDir()); r.code != 75 || !strings.Contains(r.reason, "HEALTH_WARN") {
		t.Fatalf("%+v", r)
	}
	g := newFake(t, "ceph")
	g.answer(0, "HEALTH_OK\n", "ceph", "health")
	if r := g.run("ceph.sh", "check", t.TempDir()); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	h := newFake(t, "ceph")
	h.answer(1, "timed out\n", "ceph", "health")
	if r := h.run("ceph.sh", "check", t.TempDir()); r.code != 1 {
		t.Fatalf("%+v", r)
	}
}

func etcdMembers(n int, learners int) string {
	var ms []map[string]any
	for i := range n {
		ms = append(ms, map[string]any{"name": "m" + strconv.Itoa(i), "isLearner": i < learners})
	}
	b, _ := json.Marshal(map[string]any{"members": ms})
	return string(b)
}

func TestEtcd(t *testing.T) {
	needTools(t)
	healthy := `[{"endpoint":"a","health":true},{"endpoint":"b","health":true},{"endpoint":"c","health":true}]`
	for _, c := range []struct {
		name          string
		members       string
		health        string
		healthCode    int
		code          int
		reasonContain string
	}{
		{"pass", etcdMembers(3, 0), healthy, 0, 0, ""},
		{"unhealthy member defers", etcdMembers(3, 0), `[{"endpoint":"a","health":true},{"endpoint":"b","health":false},{"endpoint":"c","health":true}]`, 1, 75, "b"},
		{"too small cluster blocks", etcdMembers(2, 0), healthy, 0, 1, "quorum"},
		{"learners don't count", etcdMembers(3, 1), healthy, 0, 1, "quorum"},
		{"unreadable health fails", etcdMembers(3, 0), "context deadline exceeded", 1, 1, ""},
		{"no health output fails", etcdMembers(3, 0), "", 1, 1, ""},
		{"fewer answers than members fails", etcdMembers(3, 0), `[{"endpoint":"a","health":true}]`, 0, 1, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, "etcdctl")
			f.answer(0, c.members, "etcdctl", "member", "list", "-w", "json")
			f.answer(c.healthCode, c.health, "etcdctl", "endpoint", "health", "--cluster", "-w", "json")
			r := f.run("etcd.sh", "check", t.TempDir())
			if r.code != c.code || !strings.Contains(r.reason, c.reasonContain) {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestKafka(t *testing.T) {
	ur := []string{"kafka-topics.sh", "--bootstrap-server", "localhost:9092", "--describe", "--under-replicated-partitions"}
	mi := []string{"kafka-topics.sh", "--bootstrap-server", "localhost:9092", "--describe", "--under-min-isr-partitions"}
	for _, c := range []struct {
		name           string
		urOut, miOut   string
		urCode         int
		code           int
		reasonContains string
	}{
		{"pass", "", "", 0, 0, ""},
		{"under-replicated defers", "Topic: orders\tPartition: 3\tLeader: 1\n", "", 0, 75, "under-replicated"},
		{"under min ISR defers", "", "Topic: orders\tPartition: 1\tLeader: 2\n", 0, 75, "min ISR"},
		{"unreachable fails", "", "", 1, 1, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, "kafka-topics.sh")
			f.answer(c.urCode, c.urOut, ur...)
			f.answer(0, c.miOut, mi...)
			r := f.run("kafka.sh", "check", t.TempDir())
			if r.code != c.code || !strings.Contains(r.reason, c.reasonContains) {
				t.Fatalf("%+v", r)
			}
		})
	}
}

// fakePatroni is Patroni's REST API for one member of a three-member cluster.
type fakePatroni struct {
	mu          sync.Mutex
	role        []string // answers to GET /patroni, in turn; the last repeats
	state       string
	repl        string
	members     string
	switchCode  int
	switchovers []string
}

func (p *fakePatroni) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "GET /patroni":
		role := p.role[0]
		if len(p.role) > 1 {
			p.role = p.role[1:]
		}
		json.NewEncoder(w).Encode(map[string]any{
			"state": p.state, "role": role, "replication_state": p.repl,
			"patroni": map[string]string{"name": "pg-1", "scope": "main"},
		})
	case "GET /cluster":
		w.Write([]byte(p.members))
	case "POST /switchover":
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		p.switchovers = append(p.switchovers, body["leader"])
		w.WriteHeader(p.switchCode)
	default:
		w.WriteHeader(404)
	}
}

const patroniHealthy = `{"members":[{"name":"pg-1","role":"leader","state":"running","lag":0},{"name":"pg-2","role":"replica","state":"streaming","lag":0},{"name":"pg-3","role":"replica","state":"streaming","lag":512}]}`

func newPatroni(t *testing.T, p *fakePatroni) (*fake, []string) {
	needTools(t)
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return newFake(t), []string{"PATRONI_URL=" + srv.URL, "WAIT_POLL=0.05", "WAIT_TIMEOUT=1"}
}

func TestPatroniCheck(t *testing.T) {
	for _, c := range []struct {
		name, members string
		code          int
		reason        string
	}{
		{"pass", patroniHealthy, 0, ""},
		{"member not streaming defers", strings.Replace(patroniHealthy, `"state":"streaming","lag":512`, `"state":"starting","lag":512`, 1), 75, "pg-3"},
		{"member lagging defers", strings.Replace(patroniHealthy, `"lag":512`, `"lag":104857600`, 1), 75, "pg-3"},
		{"lag unknown defers", strings.Replace(patroniHealthy, `"lag":512`, `"lag":"unknown"`, 1), 75, "pg-3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, env := newPatroni(t, &fakePatroni{role: []string{"replica"}, members: c.members})
			if r := f.run("patroni.sh", "check", t.TempDir(), env...); r.code != c.code || !strings.Contains(r.reason, c.reason) {
				t.Fatalf("%+v", r)
			}
		})
	}
	f := newFake(t)
	if r := f.run("patroni.sh", "check", t.TempDir(), "PATRONI_URL=http://127.0.0.1:1"); r.code != 1 {
		t.Fatalf("unreachable: %+v", r)
	}
}

func TestPatroniDrainSwitchesLeaderAway(t *testing.T) {
	p := &fakePatroni{role: []string{"primary", "primary", "replica"}, state: "running", switchCode: 200}
	f, env := newPatroni(t, p)
	if r := f.run("patroni.sh", "drain", t.TempDir(), env...); r.code != 0 || !slices.Equal(p.switchovers, []string{"pg-1"}) {
		t.Fatalf("%+v, switchovers %v", r, p.switchovers)
	}
}

// A standby leader leads too: the drain waits until it has handed over.
func TestPatroniDrainWaitsForStandbyLeader(t *testing.T) {
	p := &fakePatroni{role: []string{"standby_leader", "standby_leader", "standby_leader", "replica"}, state: "running", switchCode: 200}
	f, env := newPatroni(t, p)
	if r := f.run("patroni.sh", "drain", t.TempDir(), env...); r.code != 0 || len(p.role) != 1 {
		t.Fatalf("%+v, roles left %v", r, p.role)
	}
	q := &fakePatroni{role: []string{"standby_leader"}, state: "running", switchCode: 200}
	g, env2 := newPatroni(t, q)
	if r := g.run("patroni.sh", "drain", t.TempDir(), env2...); r.code != 1 || !strings.Contains(r.reason, "still leads") {
		t.Fatalf("never hands over: %+v", r)
	}
}

func TestPatroniDrainReplicaDoesNothing(t *testing.T) {
	p := &fakePatroni{role: []string{"replica"}, state: "running"}
	f, env := newPatroni(t, p)
	if r := f.run("patroni.sh", "drain", t.TempDir(), env...); r.code != 0 || len(p.switchovers) != 0 {
		t.Fatalf("%+v, switchovers %v", r, p.switchovers)
	}
}

func TestPatroniSwitchoverRefusedDefers(t *testing.T) {
	p := &fakePatroni{role: []string{"primary"}, state: "running", switchCode: 503}
	f, env := newPatroni(t, p)
	if r := f.run("patroni.sh", "drain", t.TempDir(), env...); r.code != 75 {
		t.Fatalf("%+v", r)
	}
}

func TestPatroniRestoreWaitsForStreaming(t *testing.T) {
	p := &fakePatroni{role: []string{"replica"}, state: "running", repl: "streaming"}
	f, env := newPatroni(t, p)
	if r := f.run("patroni.sh", "restore", t.TempDir(), append(env, "REBOOT_ORCHESTRATOR_RESTORE=after-boot")...); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	q := &fakePatroni{role: []string{"replica"}, state: "starting", repl: ""}
	g, env2 := newPatroni(t, q)
	if r := g.run("patroni.sh", "restore", t.TempDir(), append(env2, "REBOOT_ORCHESTRATOR_RESTORE=after-boot")...); r.code != 1 || !strings.Contains(r.reason, "not up") {
		t.Fatalf("never streaming: %+v", r)
	}
	// After an aborted attempt the runner may have just restarted the
	// member, so the restore waits for it there too.
	h, env3 := newPatroni(t, &fakePatroni{role: []string{"replica"}, state: "starting"})
	if r := h.run("patroni.sh", "restore", t.TempDir(), append(env3, "REBOOT_ORCHESTRATOR_RESTORE=aborted")...); r.code != 1 || !strings.Contains(r.reason, "not up") {
		t.Fatalf("aborted: %+v", r)
	}
}

func TestTier2HooksParse(t *testing.T) {
	for name, phase := range map[string]hook.Phase{
		"nomad.hook": hook.Drain, "consul.hook": hook.Drain, "pacemaker.hook": hook.Drain,
		"ceph.hook": hook.Drain, "ceph-health.hook": hook.Precondition,
		"patroni.hook": hook.Drain, "patroni-health.hook": hook.Precondition,
		"etcd.hook": hook.Precondition, "kafka.hook": hook.Precondition,
	} {
		f, err := unitfile.Load(name, []string{"."}, os.DirFS("."))
		if err != nil {
			t.Fatal(err)
		}
		h, err := hook.Parse(f, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		script := "/usr/local/libexec/" + strings.SplitN(strings.TrimSuffix(name, ".hook"), "-", 2)[0] + ".sh"
		if h.Phase != phase || h.ExecStart[0] != script {
			t.Errorf("%s parsed as %+v", name, h)
		}
		// A false condition skips a hook silently: a safety check that isn't
		// there must not look like one that passed.
		if c := f.Values("Hook", "ConditionPathExists"); len(c) != 0 {
			t.Errorf("%s has conditions %v", name, c)
		}
	}
}

func TestPacemakerOtherTrueValuesAreStandby(t *testing.T) {
	for _, v := range []string{"true", "yes", "1"} {
		f := newFake(t, "pcs", "crm_standby", "crm_mon")
		f.answer(0, v+"\n", "crm_standby", "--query", "--quiet")
		if r := f.run("pacemaker.sh", "drain", t.TempDir(), fastEnv()...); r.code != 0 || f.called("pcs", "node", "standby", "--wait=600") {
			t.Fatalf("%s: %+v, calls %q", v, r, f.calls())
		}
	}
}

func TestPatroniNoLeaderDefers(t *testing.T) {
	noLeader := strings.Replace(patroniHealthy, `"role":"leader"`, `"role":"replica"`, 1)
	f, env := newPatroni(t, &fakePatroni{role: []string{"replica"}, members: noLeader})
	if r := f.run("patroni.sh", "check", t.TempDir(), env...); r.code != 75 || !strings.Contains(r.reason, "leader") {
		t.Fatalf("%+v", r)
	}
}
