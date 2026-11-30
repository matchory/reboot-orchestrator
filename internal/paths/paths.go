package paths

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Paths locates every file the tool touches. Its methods return logical
// absolute paths for use with FS(), which is rooted at Root; Abs maps a
// logical path to the OS path for os.* calls. Empty Root means "/".
type Paths struct{ Root string }

func (p Paths) Abs(path string) string {
	if p.Root == "" {
		return path
	}
	return filepath.Join(p.Root, path)
}

func (p Paths) ConfigFile() string { return "/etc/reboot-orchestrator/reboot-orchestrator.conf" }

func (p Paths) ConfigDropinDirs() []string {
	return []string{
		"/etc/reboot-orchestrator/reboot-orchestrator.conf.d",
		"/run/reboot-orchestrator/reboot-orchestrator.conf.d",
		"/usr/lib/reboot-orchestrator/reboot-orchestrator.conf.d",
	}
}

func (p Paths) HookDirs() []string {
	return []string{
		"/etc/reboot-orchestrator/hooks",
		"/run/reboot-orchestrator/hooks",
		"/usr/local/lib/reboot-orchestrator/hooks",
		"/usr/lib/reboot-orchestrator/hooks",
	}
}

func (p Paths) StateDir() string   { return "/var/lib/reboot-orchestrator" }
func (p Paths) RunDir() string     { return "/run/reboot-orchestrator" }
func (p Paths) BootIDFile() string { return "/proc/sys/kernel/random/boot_id" }

// Rel maps a logical absolute path to the unrooted form FS() expects.
func Rel(logical string) string {
	return strings.TrimPrefix(path.Clean(logical), "/")
}

// FS is rooted at Root; unitfile needs the fs.ReadLinkFS that os.DirFS
// implements to detect /dev/null masks.
func (p Paths) FS() fs.FS {
	if p.Root == "" {
		return os.DirFS("/")
	}
	return os.DirFS(p.Root)
}
