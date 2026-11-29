package paths

import (
	"io/fs"
	"testing"
)

func TestLogicalPathsAndAbs(t *testing.T) {
	p := Paths{Root: "/r"}
	if p.StateDir() != "/var/lib/reboot-orchestrator" || p.ConfigDropinDirs()[0] != "/etc/reboot-orchestrator/reboot-orchestrator.conf.d" {
		t.Error(p.StateDir(), p.ConfigDropinDirs())
	}
	if p.Abs(p.RunDir()) != "/r/run/reboot-orchestrator" || (Paths{}).Abs("/x") != "/x" {
		t.Error(p.Abs(p.RunDir()))
	}
	if _, ok := p.FS().(fs.ReadLinkFS); !ok {
		t.Error("FS is not a ReadLinkFS")
	}
}
