package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
	"github.com/matchory/reboot-orchestrator/contrib/internal/httpapi"
)

const defaultIgnore = "RebootOrchestrator.*"

type settings struct {
	URL              *url.URL
	Selector, Ignore string
	Timeout          time.Duration
}

func loadSettings(getenv func(string) string, hostname string) (settings, error) {
	u, err := httpapi.ParseURL("PROMETHEUS_URL", getenv("PROMETHEUS_URL"))
	if err != nil {
		return settings{}, err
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

func query(s settings) string {
	return fmt.Sprintf(`ALERTS{alertstate="firing",%s,alertname!~"%s"}`, s.Selector, s.Ignore)
}

// check defers (75) while a matching alert fires. Any failure to get a clear
// answer blocks, since firing alerts could not be ruled out. Error text is
// built by httpapi, which keeps credentials out of the reason.
func check(ctx context.Context, c *http.Client, s settings) (int, string) {
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()

	var body struct {
		Status string
		Error  string
		Data   struct {
			ResultType string
			Result     []struct{ Metric map[string]string }
		}
	}
	api := httpapi.Client{Base: s.URL, HTTP: c}
	status, err := api.Do(ctx, http.MethodGet, "/api/v1/query", url.Values{"query": {query(s)}}, nil, &body)
	if err != nil {
		return hookexit.Fail, "prometheus: " + err.Error()
	}
	if status != http.StatusOK {
		return hookexit.Fail, fmt.Sprintf("prometheus: %s: HTTP %d", httpapi.Endpoint(s.URL), status)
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
