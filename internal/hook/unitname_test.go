package hook

import "testing"

func TestTransientUnitName(t *testing.T) {
	got := TransientUnitName(Drain, "start", "es@node-1.hook")
	if want := `reboot-orchestrator-drain-start-es\x40node\x2d1.service`; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if a, b := TransientUnitName(Drain, "start", "a-b.hook"), TransientUnitName(Drain, "start", "a_b.hook"); a == b {
		t.Errorf("collision: %q", a)
	}
	if got := TransientUnitName(Health, "start", ".x.hook"); got != `reboot-orchestrator-health-start-\x2ex.service` {
		t.Errorf("leading dot: %q", got)
	}
	if got := TransientUnitName(Health, "start", "a:b.c.hook"); got != `reboot-orchestrator-health-start-a:b.c.service` {
		t.Errorf("allowed chars: %q", got)
	}
}
