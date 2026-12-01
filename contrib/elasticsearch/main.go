// Command elasticsearch is a drain hook for one Elasticsearch node.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
	"github.com/matchory/reboot-orchestrator/contrib/internal/httpapi"
)

func main() {
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), `Usage: elasticsearch drain|restore

drain exits 75 until the cluster is green with nothing moving (and every index
has a replica), then restricts shard allocation to primaries, unless an
operator restricted it, and flushes. restore waits for the node to rejoin and
lifts the restriction it made.

Environment:
  ES_URL             this node's URL; user info is sent as basic auth (required)
  ES_NODE_NAME       this node's name in the cluster (default: the host name)
  REQUIRE_REPLICAS   1 (default) defers while an index has no replica; 0 skips that
  ES_POLL_INTERVAL   between rejoin checks, a systemd time span (default 5s)
  ES_REJOIN_TIMEOUT  how long restore waits for the node (default 300s)
`)
	}
	flag.Parse()
	host, _ := os.Hostname()
	os.Exit(run(context.Background(), flag.Args(), os.Getenv, host, os.Stderr))
}

func run(ctx context.Context, args []string, getenv func(string) string, host string, stderr io.Writer) int {
	finish := func(code int, reason string) int { return hookexit.Finish(code, reason, getenv, stderr) }
	if len(args) != 1 || args[0] != "drain" && args[0] != "restore" {
		return finish(hookexit.Fail, "usage: elasticsearch drain or restore")
	}
	s, err := loadSettings(getenv, host)
	if err != nil {
		return finish(hookexit.Fail, err.Error())
	}
	stateDir := getenv("STATE_DIRECTORY")
	if stateDir == "" {
		return finish(hookexit.Fail, "STATE_DIRECTORY is not set")
	}
	if args[0] == "drain" {
		return finish(drain(ctx, s, stateDir))
	}
	return finish(restore(ctx, s, stateDir))
}

func loadSettings(getenv func(string) string, host string) (settings, error) {
	u, err := httpapi.ParseURL("ES_URL", getenv("ES_URL"))
	if err != nil {
		return settings{}, err
	}
	s := settings{URL: u, Node: getenv("ES_NODE_NAME"), HTTP: http.DefaultClient}
	if s.Node == "" {
		s.Node = host
	}
	if s.Node == "" {
		return settings{}, errors.New("ES_NODE_NAME: required, the host name is unknown")
	}
	switch getenv("REQUIRE_REPLICAS") {
	case "", "1":
		s.RequireReplicas = true
	case "0":
	default:
		return settings{}, errors.New("REQUIRE_REPLICAS: want 0 or 1")
	}
	if s.Poll, err = hookexit.EnvDuration(getenv, "ES_POLL_INTERVAL", 5*time.Second); err != nil {
		return settings{}, fmt.Errorf("ES_POLL_INTERVAL: %v", err)
	}
	if s.RejoinTimeout, err = hookexit.EnvDuration(getenv, "ES_REJOIN_TIMEOUT", 300*time.Second); err != nil {
		return settings{}, fmt.Errorf("ES_REJOIN_TIMEOUT: %v", err)
	}
	return s, nil
}
