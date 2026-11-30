package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRunInvalidSettingsBlock(t *testing.T) {
	var stderr bytes.Buffer
	if got := run(func(string) string { return "" }, "h", &stderr); got != 1 {
		t.Errorf("code = %d", got)
	}
	if !strings.Contains(stderr.String(), "PROMETHEUS_URL") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestRunFiringDefers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(vector("DiskFull")))
	}))
	defer srv.Close()
	env := map[string]string{"PROMETHEUS_URL": srv.URL, "PROMETHEUS_ALERT_SELECTOR": `instance="%H"`}
	var stderr bytes.Buffer
	if got := run(func(k string) string { return env[k] }, "h", &stderr); got != 75 {
		t.Errorf("code = %d, stderr %q", got, stderr.String())
	}
}

func TestRunCredentialsNotInStderr(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()
	env := map[string]string{
		"PROMETHEUS_URL":            strings.Replace(base, "http://", "http://reader:s3cret@", 1),
		"PROMETHEUS_ALERT_SELECTOR": `instance="%H"`,
	}
	var stderr bytes.Buffer
	if got := run(func(k string) string { return env[k] }, "h", &stderr); got != 1 || strings.Contains(stderr.String(), "s3cret") {
		t.Errorf("code = %d, stderr %q", got, stderr.String())
	}
}
