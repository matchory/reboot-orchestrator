package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestInvalidLabelBlocks(t *testing.T) {
	for _, l := range []string{"", "=x", "a b"} {
		if _, err := parseLabel(l); err == nil {
			t.Errorf("parseLabel(%q) passed", l)
		}
	}
	for _, l := range []string{"k", "k=v"} {
		if got, err := parseLabel(l); err != nil || got != l {
			t.Errorf("parseLabel(%q) = %q, %v", l, got, err)
		}
	}
}

func TestRunInvalidLabelBlocks(t *testing.T) {
	var stderr bytes.Buffer
	getenv := func(k string) string {
		if k == "DOCKER_BLOCK_LABEL" {
			return "a b"
		}
		return ""
	}
	if got := run(getenv, t.TempDir(), &stderr); got != 1 {
		t.Errorf("code = %d", got)
	}
	if !strings.Contains(stderr.String(), "DOCKER_BLOCK_LABEL: ") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestRunDefaultLabelNoDockerdPasses(t *testing.T) {
	var stderr bytes.Buffer
	if got := run(func(string) string { return "" }, t.TempDir(), &stderr); got != 0 {
		t.Errorf("code = %d, stderr %q", got, stderr.String())
	}
}
