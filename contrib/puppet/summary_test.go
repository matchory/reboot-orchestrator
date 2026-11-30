package main

import (
	"strings"
	"testing"
)

const fixture = `---
version:
  config: "1764457200"
  puppet: 8.10.0
resources:
  changed: 3
  corrective_change: 0
  failed: 0
  failed_to_restart: 0
  out_of_sync: 3
  restarted: 0
  scheduled: 0
  skipped: 0
  total: 412
time:
  config_retrieval: 2.51
  total: 14.2
  last_run: 1764460800
changes:
  total: 3
events:
  failure: 0
  success: 3
  total: 3
`

func TestParseSummary(t *testing.T) {
	got, err := parseSummary(strings.NewReader(fixture))
	if err != nil {
		t.Fatal(err)
	}
	want := Summary{LastRun: 1764460800}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestParseSummaryRejectsGarbage(t *testing.T) {
	tests := map[string]string{
		"tabs":        strings.Replace(fixture, "  failed: 0", "\tfailed: 0", 1),
		"bad count":   strings.Replace(fixture, "failed: 0", "failed: many", 1),
		"no last_run": strings.Replace(fixture, "  last_run: 1764460800\n", "", 1),
		"no events":   strings.Split(fixture, "events:")[0],
		"negative":    strings.Replace(fixture, "failed: 0", "failed: -1", 1),
		"empty":       "",
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := parseSummary(strings.NewReader(in)); err == nil {
				t.Error("want an error")
			}
		})
	}
}
