// Command storage is a precondition hook: no RAID or ZFS rebuild is running
// and nothing is degraded.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

const zpoolTimeout = 60 * time.Second

func main() {
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), `Usage: storage

Exits 75 while an md array resyncs, recovers or reshapes, or a ZFS pool
resilvers; 1 when an array or pool is degraded and not rebuilding, or zpool
does not answer within 60s; 0 otherwise. md checks and ZFS scrubs pass.

No settings.
`)
	}
	flag.Parse()
	zpool, _ := exec.LookPath("zpool")
	os.Exit(run(context.Background(), os.Getenv, "/", zpool, zpoolTimeout, os.Stderr))
}

func run(ctx context.Context, getenv func(string) string, root, zpool string, timeout time.Duration, stderr io.Writer) int {
	// zpool without the module loaded has no pools to report, only an error.
	if _, err := os.Stat(filepath.Join(root, "dev/zfs")); err != nil {
		zpool = ""
	}
	code, reason := checkMD(root)
	if code != hookexit.Fail {
		if zc, zr := checkZFS(ctx, zpool, timeout); zc == hookexit.Fail || code == hookexit.Pass {
			code, reason = zc, zr
		}
	}
	return hookexit.Finish(code, reason, getenv, stderr)
}
