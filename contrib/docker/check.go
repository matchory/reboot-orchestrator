package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

// maxBody caps the answer; a truncated body fails to decode and so blocks.
const maxBody = 8 << 20

var dockerdPaths = []string{"usr/bin/dockerd", "usr/sbin/dockerd"}

// check blocks while a running container carries label. Hosts without dockerd
// pass; once dockerd is installed, an unreachable or erroring daemon blocks,
// since running containers could not be ruled out. root is the filesystem root
// the dockerd and socket paths hang off.
func check(ctx context.Context, root, label string, timeout time.Duration) (int, string) {
	installed := false
	for _, p := range dockerdPaths {
		full := filepath.Join(root, p)
		_, err := os.Stat(full)
		if err == nil {
			installed = true
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return hookexit.Fail, fmt.Sprintf("dockerd %s: %v", full, err)
		}
	}
	if !installed {
		return hookexit.Pass, ""
	}

	names, err := labelled(ctx, filepath.Join(root, "run/docker.sock"), label, timeout)
	if err != nil {
		return hookexit.Fail, "docker: " + err.Error()
	}
	if len(names) == 0 {
		return hookexit.Pass, ""
	}
	sort.Strings(names)
	return hookexit.Fail, "blocked by container " + strings.Join(names, ", ")
}

func labelled(ctx context.Context, sock, label string, timeout time.Duration) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
		DisableKeepAlives: true,
	}}
	filters, err := json.Marshal(map[string][]string{"label": {label}})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://docker/containers/json?filters="+url.QueryEscape(string(filters)), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var containers []struct{ Names []string }
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&containers); err != nil {
		return nil, err
	}
	var names []string
	for _, c := range containers {
		if len(c.Names) == 0 {
			names = append(names, "(unnamed)")
			continue
		}
		names = append(names, strings.TrimPrefix(c.Names[0], "/"))
	}
	return names, nil
}
