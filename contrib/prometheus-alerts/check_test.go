package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func testSettings(t *testing.T, raw string) settings {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return settings{URL: u, Selector: `instance=~"%H.*"`, Ignore: "RebootOrchestrator.*", Timeout: 5 * time.Second}
}

func vector(names ...string) string {
	var items []string
	for _, n := range names {
		items = append(items, `{"metric":{"alertname":"`+n+`"},"value":[1,"1"]}`)
	}
	return `{"status":"success","data":{"resultType":"vector","result":[` + strings.Join(items, ",") + `]}}`
}

func TestFiringAlertsDefer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := `ALERTS{alertstate="firing",instance=~"web-1.*",alertname!~"RebootOrchestrator.*"}`
		if got := r.URL.Query().Get("query"); got != want {
			t.Errorf("query = %q, want %q", got, want)
		}
		if r.URL.Path != "/api/v1/query" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Write([]byte(vector("DiskFull", "BackupRunning", "DiskFull")))
	}))
	defer srv.Close()
	s, err := loadSettings(func(k string) string {
		return map[string]string{"PROMETHEUS_URL": srv.URL, "PROMETHEUS_ALERT_SELECTOR": `instance=~"%H.*"`}[k]
	}, "web-1")
	if err != nil {
		t.Fatal(err)
	}
	code, reason := check(context.Background(), srv.Client(), s)
	if code != 75 || reason != "firing alerts: BackupRunning, DiskFull" {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestPathPrefixKept(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prom/api/v1/query" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Write([]byte(vector()))
	}))
	defer srv.Close()
	for _, suffix := range []string{"/prom", "/prom/"} {
		if code, reason := check(context.Background(), srv.Client(), testSettings(t, srv.URL+suffix)); code != 0 {
			t.Errorf("%s: got %d, %q", suffix, code, reason)
		}
	}
}

func TestNoAlertsPass(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(vector()))
	}))
	defer srv.Close()
	if code, reason := check(context.Background(), srv.Client(), testSettings(t, srv.URL)); code != 0 {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestCredentialsSentAsBasicAuth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "reader" || p != "s3cret" {
			t.Errorf("basic auth = %q, %q, %v", u, p, ok)
		}
		w.Write([]byte(vector()))
	}))
	defer srv.Close()
	withUser := strings.Replace(srv.URL, "http://", "http://reader:s3cret@", 1)
	if code, reason := check(context.Background(), srv.Client(), testSettings(t, withUser)); code != 0 {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestReasonRedactsCredentials(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer failing.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	for name, base := range map[string]string{"500": failing.URL, "refused": closedURL} {
		withUser := strings.Replace(base, "http://", "http://reader:s3cret@", 1)
		code, reason := check(context.Background(), http.DefaultClient, testSettings(t, withUser))
		if code != 1 || strings.Contains(reason, "s3cret") || strings.Contains(reason, "reader") || !strings.HasPrefix(reason, "prometheus: ") {
			t.Errorf("%s: got %d, %q", name, code, reason)
		}
	}
}

func TestUnexpectedAnswerBlocks(t *testing.T) {
	for name, body := range map[string]string{
		"error status": `{"status":"error","error":"bad"}`,
		"matrix":       `{"status":"success","data":{"resultType":"matrix","result":[]}}`,
		"no alertname": `{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1,"1"]}]}}`,
		"not json":     `<html>`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte(body))
			}))
			defer srv.Close()
			if code, reason := check(context.Background(), srv.Client(), testSettings(t, srv.URL)); code != 1 {
				t.Errorf("got %d, %q", code, reason)
			}
		})
	}
}

func TestUnreachableBlocks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()
	s := testSettings(t, srv.URL)
	s.Timeout = 100 * time.Millisecond
	if code, reason := check(context.Background(), srv.Client(), s); code != 1 {
		t.Errorf("got %d, %q", code, reason)
	}
}

func TestLoadSettings(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
		ignore  string
	}{
		{"ok", map[string]string{"PROMETHEUS_URL": "https://p", "PROMETHEUS_ALERT_SELECTOR": `job="x"`}, "", "RebootOrchestrator.*"},
		{"custom ignore", map[string]string{"PROMETHEUS_URL": "https://p", "PROMETHEUS_ALERT_SELECTOR": `job="x"`, "PROMETHEUS_ALERT_IGNORE": "A|B"}, "", "A|B"},
		{"missing url", map[string]string{"PROMETHEUS_ALERT_SELECTOR": `job="x"`}, "PROMETHEUS_URL", ""},
		{"bad scheme", map[string]string{"PROMETHEUS_URL": "ftp://x", "PROMETHEUS_ALERT_SELECTOR": `job="x"`}, "PROMETHEUS_URL", ""},
		{"no host", map[string]string{"PROMETHEUS_URL": "http://", "PROMETHEUS_ALERT_SELECTOR": `job="x"`}, "PROMETHEUS_URL", ""},
		{"missing selector", map[string]string{"PROMETHEUS_URL": "https://p"}, "PROMETHEUS_ALERT_SELECTOR", ""},
		{"blank selector", map[string]string{"PROMETHEUS_URL": "https://p", "PROMETHEUS_ALERT_SELECTOR": "  "}, "PROMETHEUS_ALERT_SELECTOR", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := loadSettings(func(k string) string { return tt.env[k] }, "h")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want mention of %s", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if s.Ignore != tt.ignore {
				t.Errorf("Ignore = %q", s.Ignore)
			}
		})
	}
}

func TestLoadSettingsErrorOmitsCredentials(t *testing.T) {
	_, err := loadSettings(func(k string) string {
		if k == "PROMETHEUS_URL" {
			return "ftp://reader:s3cret@x"
		}
		return ""
	}, "h")
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("err = %v", err)
	}
}

func TestLoadSettingsSchemelessURLNamesNoPart(t *testing.T) {
	_, err := loadSettings(func(k string) string {
		if k == "PROMETHEUS_URL" {
			return "reader:s3cret@prom:9090"
		}
		return ""
	}, "h")
	if err == nil {
		t.Fatal("no error")
	}
	for _, part := range []string{"reader", "s3cret", "prom", "9090"} {
		if strings.Contains(err.Error(), part) {
			t.Errorf("err %q names %q", err, part)
		}
	}
}
