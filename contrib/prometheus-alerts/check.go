package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

// maxBody caps the answer; a truncated body fails to decode and so blocks.
const maxBody = 8 << 20

const defaultIgnore = "RebootOrchestrator.*"

type settings struct {
	URL              *url.URL
	Selector, Ignore string
	Timeout          time.Duration
}

func loadSettings(getenv func(string) string, hostname string) (settings, error) {
	raw := getenv("PROMETHEUS_URL")
	if raw == "" {
		return settings{}, errors.New("PROMETHEUS_URL: required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		// url.Error quotes the raw value, credentials included.
		return settings{}, errors.New("PROMETHEUS_URL: not a valid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		// Without an http(s) scheme the "scheme" may be a username.
		return settings{}, errors.New("PROMETHEUS_URL: want an http or https URL")
	}
	if u.Host == "" {
		return settings{}, fmt.Errorf("PROMETHEUS_URL: want an http or https URL with a host, got %s", endpoint(u))
	}
	sel := strings.TrimSpace(getenv("PROMETHEUS_ALERT_SELECTOR"))
	if sel == "" {
		return settings{}, errors.New("PROMETHEUS_ALERT_SELECTOR: required")
	}
	ignore := getenv("PROMETHEUS_ALERT_IGNORE")
	if ignore == "" {
		ignore = defaultIgnore
	}
	return settings{
		URL:      u,
		Selector: strings.ReplaceAll(sel, "%H", hostname),
		Ignore:   ignore,
		Timeout:  30 * time.Second,
	}, nil
}

// endpoint names the server for reasons: no username, password or query.
func endpoint(u *url.URL) string {
	return u.Scheme + "://" + u.Host + u.Path
}

func query(s settings) string {
	return fmt.Sprintf(`ALERTS{alertstate="firing",%s,alertname!~"%s"}`, s.Selector, s.Ignore)
}

// check defers (75) while a matching alert fires. Any failure to get a clear
// answer blocks, since firing alerts could not be ruled out. Error text is
// built from endpoint(), never the raw URL so credentials never reach the reason.
func check(ctx context.Context, c *http.Client, s settings) (int, string) {
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()

	target := *s.URL
	target.User = nil
	target.Path = strings.TrimRight(target.Path, "/") + "/api/v1/query"
	target.RawPath = ""
	target.RawQuery = url.Values{"query": {query(s)}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return hookexit.Fail, "prometheus: cannot build request"
	}
	if s.URL.User != nil {
		pw, _ := s.URL.User.Password()
		req.SetBasicAuth(s.URL.User.Username(), pw)
	}
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return hookexit.Fail, fmt.Sprintf("prometheus: %s: %v", endpoint(s.URL), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return hookexit.Fail, fmt.Sprintf("prometheus: %s: HTTP %d", endpoint(s.URL), resp.StatusCode)
	}
	var body struct {
		Status string
		Error  string
		Data   struct {
			ResultType string
			Result     []struct{ Metric map[string]string }
		}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&body); err != nil {
		return hookexit.Fail, "prometheus: unreadable answer: " + err.Error()
	}
	if body.Status != "success" {
		return hookexit.Fail, "prometheus: query failed: " + body.Error
	}
	if body.Data.ResultType != "vector" {
		return hookexit.Fail, "prometheus: unexpected result type " + body.Data.ResultType
	}
	seen := map[string]bool{}
	for _, r := range body.Data.Result {
		name := r.Metric["alertname"]
		if name == "" {
			return hookexit.Fail, "prometheus: series without alertname"
		}
		seen[name] = true
	}
	if len(seen) == 0 {
		return hookexit.Pass, ""
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return hookexit.TempFail, "firing alerts: " + strings.Join(names, ", ")
}
