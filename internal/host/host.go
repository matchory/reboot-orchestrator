// Package host holds the host-wide facts and locks that run and the post-boot
// commands share.
package host

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/matchory/reboot-orchestrator/internal/paths"
)

var ErrLocked = errors.New("locked")

// LockRun takes the run lock without waiting; ErrLocked if another command holds it.
func LockRun(p paths.Paths) (unlock func(), err error) {
	dir := p.Abs(p.RunDir())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "run.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}

// CurrentBootID reads the kernel's id of this boot.
func CurrentBootID(p paths.Paths) (string, error) {
	b, err := fs.ReadFile(p.FS(), strings.TrimPrefix(p.BootIDFile(), "/"))
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(b))
	if id == "" {
		return "", errors.New("empty")
	}
	return id, nil
}
