// Command docker is a precondition hook: no running container opts out of reboots.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

const defaultLabel = "reboot-orchestrator.block=true"

func main() {
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), `Usage: docker

Exits 1 while a running container carries the blocking label, or when dockerd
is installed but its daemon cannot be queried. Hosts without dockerd pass.

Environment:
  DOCKER_BLOCK_LABEL  label that blocks, key or key=value
                      (default reboot-orchestrator.block=true)
`)
	}
	flag.Parse()
	os.Exit(run(os.Getenv, "/", os.Stderr))
}

func run(getenv func(string) string, root string, stderr io.Writer) int {
	label := defaultLabel
	if v := getenv("DOCKER_BLOCK_LABEL"); v != "" {
		label = v
	}
	label, err := parseLabel(label)
	if err != nil {
		return hookexit.Finish(hookexit.Fail, "DOCKER_BLOCK_LABEL: "+err.Error(), getenv, stderr)
	}
	code, reason := check(context.Background(), root, label, 60*time.Second)
	return hookexit.Finish(code, reason, getenv, stderr)
}

// parseLabel accepts a label filter, key or key=value, without whitespace.
func parseLabel(s string) (string, error) {
	if s == "" {
		return "", errors.New("empty label")
	}
	if strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return "", fmt.Errorf("invalid label %q: whitespace or control character", s)
	}
	if strings.HasPrefix(s, "=") {
		return "", fmt.Errorf("invalid label %q: empty key", s)
	}
	return s, nil
}
