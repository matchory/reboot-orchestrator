package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestMissingSettingsFail(t *testing.T) {
	for _, env := range []map[string]string{
		{"ALERTMANAGER_MATCHERS": `instance="%H"`},
		{"ALERTMANAGER_URL": "http://am:9093"},
		{"ALERTMANAGER_URL": "http://am:9093", "ALERTMANAGER_MATCHERS": " "},
		{"ALERTMANAGER_URL": "http://am:9093", "ALERTMANAGER_MATCHERS": `a="b"`, "ALERTMANAGER_SILENCE_DURATION": "soon"},
	} {
		var stderr bytes.Buffer
		if got := run(t.Context(), []string{"drain"}, func(k string) string { return env[k] }, "web-1", &stderr); got != 1 {
			t.Errorf("%v: code %d", env, got)
		}
	}
}

func TestUsageNeedsAction(t *testing.T) {
	var stderr bytes.Buffer
	env := map[string]string{"ALERTMANAGER_URL": "http://am:9093", "ALERTMANAGER_MATCHERS": `a="b"`}
	if got := run(t.Context(), []string{"nonsense"}, func(k string) string { return env[k] }, "web-1", &stderr); got != 1 || !strings.Contains(stderr.String(), "drain or restore") {
		t.Fatalf("code %d %q", got, stderr.String())
	}
}

func TestUnknownHostNameWithHFails(t *testing.T) {
	env := map[string]string{"ALERTMANAGER_URL": "http://am:9093", "ALERTMANAGER_MATCHERS": `instance=~"%H.*"`}
	if _, err := loadSettings(func(k string) string { return env[k] }, ""); err == nil || !strings.Contains(err.Error(), "host name is unknown") {
		t.Fatalf("err %v", err)
	}
	env["ALERTMANAGER_MATCHERS"] = `job="web"`
	if _, err := loadSettings(func(k string) string { return env[k] }, ""); err != nil {
		t.Fatalf("matchers without %%H: %v", err)
	}
}
