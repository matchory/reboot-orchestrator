// Package host holds the host-wide facts and locks that run and the post-boot
// commands share.
package host

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/matchory/reboot-orchestrator/internal/paths"
)

var ErrLocked = errors.New("run or health check in progress")

// LockRun takes the run lock exclusively without waiting; ErrLocked if any
// other command holds it.
func LockRun(p paths.Paths) (unlock func(), err error) {
	return lockRun(p, syscall.LOCK_EX)
}

// LockRunShared takes the run lock shared without waiting; ErrLocked if a
// command holds it exclusively. The health check holds it shared so that
// restore, which only probes it, still runs beside it.
func LockRunShared(p paths.Paths) (unlock func(), err error) {
	return lockRun(p, syscall.LOCK_SH)
}

func lockRun(p paths.Paths, mode int) (unlock func(), err error) {
	dir := p.Abs(p.RunDir())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("run lock: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "run.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("run lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("run lock: %w", err)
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
