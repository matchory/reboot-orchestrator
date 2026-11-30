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
			// "resilver in progress", dRAID's "resilver (draid1:1s-0) in
			// progress" and its sequential "rebuild in progress".
			rebuild := strings.HasPrefix(v, "resilver") || strings.HasPrefix(v, "rebuild")
			if len(pools) > 0 && rebuild && strings.Contains(v, "in progress") {
				pools[len(pools)-1].resilver = true
			}
		}
	}
	// As for md: a pool down with nothing rebuilding wins over a resilver.
	for _, p := range pools {
		if !p.resilver && p.state != "ONLINE" {
			return hookexit.Fail, p.name + ": " + p.state
		}
	}
	for _, p := range pools {
		if p.resilver {
			return hookexit.TempFail, p.name + ": resilvering"
		}
	}
	return hookexit.Pass, ""
}
