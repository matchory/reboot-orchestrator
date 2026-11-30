package examples

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/matchory/reboot-orchestrator/internal/hook"
	"github.com/matchory/reboot-orchestrator/internal/unitfile"
)

var recipes = []string{
	"wait-for-a-backup", "nobody-logged-in", "stop-a-database", "check-a-service-after-boot", "silence-alerts",
	"one-host-per-cluster", "swarm-worker", "elasticsearch", "rabbitmq", "nomad-client", "consul-agent",
	"ceph-osd-host", "pacemaker-node", "patroni-member", "etcd-member", "kafka-broker", "faq",
}

var (
	iniBlock    = regexp.MustCompile("(?s)```ini\n(.*?)```")
	exampleLink = regexp.MustCompile(`\]\(\.\./\.\./contrib/examples/([^)#]+)\)`)
)

// A recipe's hook is the tested file, not a copy that can drift from it.
func TestRecipesShowTheirExamples(t *testing.T) {
	for _, name := range recipes {
		page, err := os.ReadFile(filepath.Join("../../docs/cookbook", name+".md"))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		linked := map[string]string{}
		for _, m := range exampleLink.FindAllStringSubmatch(string(page), -1) {
			b, err := os.ReadFile(m[1])
			if err != nil {
				t.Errorf("%s links %s: %v", name, m[1], err)
				continue
			}
			linked[m[1]] = string(b)
		}
		for _, m := range iniBlock.FindAllStringSubmatch(string(page), -1) {
			block := m[1]
			if !strings.Contains(block, "[Hook]") {
				continue
			}
			found := false
			for _, content := range linked {
				found = found || content == block
			}
			if !found {
				t.Errorf("%s: a [Hook] block matches none of the example files it links:\n%s", name, block)
			}
		}
	}
}

func TestRecipeHooksParse(t *testing.T) {
	for name, phase := range map[string]hook.Phase{
		"backup.hook": hook.Precondition, "postgresql-stop.hook": hook.Stop, "service-health.hook": hook.Health,
	} {
		f, err := unitfile.Load(name, []string{"."}, os.DirFS("."))
		if err != nil {
			t.Fatal(err)
		}
		h, err := hook.Parse(f, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if h.Phase != phase {
			t.Errorf("%s: phase %s", name, h.Phase)
		}
	}
}
