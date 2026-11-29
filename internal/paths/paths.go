package paths

import (
	"io/fs"
	"os"
	"path/filepath"
)

// Paths locates every file the tool touches; Root is prepended so tests and
// image builds can run against a directory tree. Empty Root means "/".
type Paths struct{ Root string }

func (p Paths) Abs(path string) string {
	if p.Root == "" {
		return path
	}
	return filepath.Join(p.Root, path)
}

func (p Paths) ConfigFile() string { return p.Abs("/etc/reboot-orchestrator/reboot-orchestrator.conf") }

func (p Paths) ConfigDropinDirs() []string {
	return []string{
		p.Abs("/etc/reboot-orchestrator/reboot-orchestrator.conf.d"),
		p.Abs("/run/reboot-orchestrator/reboot-orchestrator.conf.d"),
		p.Abs("/usr/lib/reboot-orchestrator/reboot-orchestrator.conf.d"),
	}
}

func (p Paths) HookDirs() []string {
	return []string{
		p.Abs("/etc/reboot-orchestrator/hooks"),
		p.Abs("/run/reboot-orchestrator/hooks"),
		p.Abs("/usr/local/lib/reboot-orchestrator/hooks"),
		p.Abs("/usr/lib/reboot-orchestrator/hooks"),
	}
}

func (p Paths) StateDir() string   { return p.Abs("/var/lib/reboot-orchestrator") }
func (p Paths) RunDir() string     { return p.Abs("/run/reboot-orchestrator") }
func (p Paths) BootIDFile() string { return p.Abs("/proc/sys/kernel/random/boot_id") }

// FS is rooted at Root; unitfile needs the fs.ReadLinkFS that os.DirFS
// implements to detect /dev/null masks.
func (p Paths) FS() fs.FS {
	if p.Root == "" {
		return os.DirFS("/")
	}
	return os.DirFS(p.Root)
}
