package paths

import (
	"io/fs"
	"testing"
)

func TestRootPrefix(t *testing.T) {
	p := Paths{Root: "/r"}
	if p.StateDir() != "/r/var/lib/reboot-orchestrator" || p.Abs("/x") != "/r/x" {
		t.Error(p.StateDir(), p.Abs("/x"))
	}
	if (Paths{}).RunDir() != "/run/reboot-orchestrator" {
		t.Error((Paths{}).RunDir())
	}
	if _, ok := p.FS().(fs.ReadLinkFS); !ok {
		t.Error("FS is not a ReadLinkFS")
	}
}
