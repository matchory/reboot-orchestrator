package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
	"github.com/matchory/reboot-orchestrator/contrib/internal/httpapi"
)

const allocation = "cluster.routing.allocation.enable"

// markerFile, in $STATE_DIRECTORY, is present while this hook's own
// allocation restriction may be in force.
const markerFile = "allocation-set-by-drain"

type settings struct {
	URL                 *url.URL
	Node                string
	RequireReplicas     bool
	Poll, RejoinTimeout time.Duration
	HTTP                *http.Client
}

type es struct {
	s     settings
	where string
}

// call sends one request with its own timeout; a non-2xx answer is an error.
func (e es) call(ctx context.Context, timeout time.Duration, method, path string, query url.Values, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	status, err := httpapi.Client{Base: e.s.URL, HTTP: e.s.HTTP}.Do(ctx, method, path, query, in, out)
	if err != nil {
		return err
	}
	if status/100 != 2 {
		return fmt.Errorf("HTTP %d", status)
	}
	return nil
}

func (e es) setAllocation(ctx context.Context, v any) error {
	return e.call(ctx, 30*time.Second, http.MethodPut, "/_cluster/settings", nil,
		map[string]any{"persistent": map[string]any{allocation: v}}, nil)
}

// drain waits for a green, settled cluster (and, unless REQUIRE_REPLICAS=0,
// a replica of every index), restricts allocation to primaries unless the
// operator restricted it, and flushes.
func drain(ctx context.Context, s settings, stateDir string) (int, string) {
	e := es{s, httpapi.Endpoint(s.URL)}
	var h map[string]any
	if err := e.call(ctx, 30*time.Second, http.MethodGet, "/_cluster/health", nil, nil, &h); err != nil {
		return hookexit.Fail, "cannot read cluster health from " + e.where
	}
	status, _ := h["status"].(string)
	if status == "" {
		status = "unknown"
	}
	if status != "green" {
		return hookexit.TempFail, "cluster is " + status + ", not green"
	}
	if n(h["relocating_shards"])+n(h["initializing_shards"]) != 0 {
		return hookexit.TempFail, "cluster is moving shards"
	}

	if s.RequireReplicas {
		var indices []struct {
			Index string
			Rep   any
		}
		q := url.Values{"h": {"index,rep"}, "format": {"json"}, "expand_wildcards": {"open,closed"}}
		if err := e.call(ctx, 30*time.Second, http.MethodGet, "/_cat/indices", q, nil, &indices); err != nil {
			return hookexit.Fail, "cannot list indices from " + e.where
		}
		var bare []string
		for _, i := range indices {
			if fmt.Sprint(i.Rep) == "0" {
				bare = append(bare, i.Index)
			}
		}
		if len(bare) > 0 {
			return hookexit.TempFail, "no replica for: " + strings.Join(bare, " ")
		}
	}

	var cs struct{ Persistent, Transient map[string]any }
	if err := e.call(ctx, 30*time.Second, http.MethodGet, "/_cluster/settings", url.Values{"flat_settings": {"true"}}, nil, &cs); err != nil {
		return hookexit.Fail, "cannot read cluster settings from " + e.where
	}
	current := "all"
	if v, ok := cs.Transient[allocation].(string); ok {
		// A transient setting outranks the persistent one the drain writes.
		if v == "all" {
			return hookexit.Fail, "a transient " + allocation + "=all would override the drain's restriction; remove it"
		}
		current = v
	} else if v, ok := cs.Persistent[allocation].(string); ok {
		current = v
	}
	marker := filepath.Join(stateDir, markerFile)
	// With the marker, a restriction is ours from an earlier cycle. Without
	// it, a restriction is the operator's and stays untouched.
	if exists(marker) || current == "all" {
		if err := os.WriteFile(marker, nil, 0o600); err != nil {
			return hookexit.Fail, "cannot write the marker: " + err.Error()
		}
		if err := e.setAllocation(ctx, "primaries"); err != nil {
			return hookexit.Fail, "cannot restrict shard allocation on " + e.where
		}
	}
	if err := e.call(ctx, 10*time.Minute, http.MethodPost, "/_flush", nil, nil, nil); err != nil {
		return hookexit.Fail, "flush failed on " + e.where
	}
	return hookexit.Pass, ""
}

// restore waits for the node to rejoin and, only if this hook restricted
// allocation, lifts the restriction and waits for yellow.
func restore(ctx context.Context, s settings, stateDir string) (int, string) {
	e := es{s, httpapi.Endpoint(s.URL)}
	deadline := time.Now().Add(s.RejoinTimeout)
	for {
		joined, err := e.nodeJoined(ctx)
		if err != nil {
			return hookexit.Fail, "cannot list the cluster's nodes from " + e.where + ": " + err.Error()
		}
		if joined {
			break
		}
		if !time.Now().Add(s.Poll).Before(deadline) {
			return hookexit.Fail, fmt.Sprintf("node %s has not rejoined the cluster after %s", s.Node, s.RejoinTimeout)
		}
		select {
		case <-ctx.Done():
			return hookexit.Fail, ctx.Err().Error()
		case <-time.After(s.Poll):
		}
	}
	marker := filepath.Join(stateDir, markerFile)
	if !exists(marker) {
		return hookexit.Pass, ""
	}
	if err := e.setAllocation(ctx, nil); err != nil {
		return hookexit.Fail, "cannot reset shard allocation on " + e.where
	}
	// Elasticsearch answers a wait that timed out with 408.
	q := url.Values{"wait_for_status": {"yellow"}, "timeout": {"5m"}}
	wctx, cancel := context.WithTimeout(ctx, 330*time.Second)
	defer cancel()
	var waited struct {
		TimedOut *bool `json:"timed_out"`
	}
	status, err := httpapi.Client{Base: s.URL, HTTP: s.HTTP}.Do(wctx, http.MethodGet, "/_cluster/health", q, nil, &waited)
	switch {
	case err != nil:
		return hookexit.Fail, "cannot read cluster health from " + e.where
	case status == http.StatusRequestTimeout, status/100 == 2 && (waited.TimedOut == nil || *waited.TimedOut):
		return hookexit.Fail, "cluster did not reach yellow within 5 minutes"
	case status/100 != 2:
		return hookexit.Fail, fmt.Sprintf("cannot read cluster health from %s: HTTP %d", e.where, status)
	}
	if err := os.Remove(marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return hookexit.Fail, "cannot remove the marker: " + err.Error()
	}
	return hookexit.Pass, ""
}

// nodeJoined is false while the node cannot be reached or answers 5xx, as
// it does while starting; a 4xx (bad credentials, say) will not go away by
// waiting, so it is an error.
func (e es) nodeJoined(ctx context.Context) (bool, error) {
	var nodes []struct{ Name string }
	q := url.Values{"h": {"name"}, "format": {"json"}}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	status, err := httpapi.Client{Base: e.s.URL, HTTP: e.s.HTTP}.Do(cctx, http.MethodGet, "/_cat/nodes", q, nil, &nodes)
	if err != nil || status/100 == 5 {
		return false, nil
	}
	if status/100 != 2 {
		return false, fmt.Errorf("HTTP %d", status)
	}
	return slices.ContainsFunc(nodes, func(n struct{ Name string }) bool { return n.Name == e.s.Node }), nil
}

// n reads a JSON number, 0 when absent.
func n(v any) float64 {
	f, _ := v.(float64)
	return f
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
