package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

// checkZFS reads `zpool status`. A resilver defers; a scrub does not, since it
// resumes after the reboot. A pool neither ONLINE nor resilvering blocks.
// zpool is the binary, "" when ZFS is not installed.
func checkZFS(ctx context.Context, zpool string, timeout time.Duration) (int, string) {
	if zpool == "" {
		return hookexit.Pass, ""
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, zpool, "status", "-p")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return hookexit.Fail, fmt.Sprintf("zpool status: no answer within %s", timeout)
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return hookexit.Fail, fmt.Sprintf("zpool status: %v: %s", err, strings.TrimSpace(string(ee.Stderr)))
		}
		return hookexit.Fail, "zpool status: " + err.Error()
	}

	type pool struct {
		name, state string
		resilver    bool
	}
	var pools []pool
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), ": ")
		if !ok {
			continue
		}
		switch k {
		case "pool":
			pools = append(pools, pool{name: v})
		case "state":
			if len(pools) > 0 {
				pools[len(pools)-1].state = v
			}
		case "scan":
			if len(pools) > 0 && strings.HasPrefix(v, "resilver in progress") {
				pools[len(pools)-1].resilver = true
			}
		}
	}
	for _, p := range pools {
		if p.resilver {
			return hookexit.TempFail, p.name + ": resilvering"
		}
	}
	for _, p := range pools {
		if p.state != "ONLINE" {
			return hookexit.Fail, p.name + ": " + p.state
		}
	}
	return hookexit.Pass, ""
}
