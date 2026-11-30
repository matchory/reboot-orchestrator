package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestRunBadMaxAgeBlocks(t *testing.T) {
	var stderr bytes.Buffer
	getenv := func(k string) string {
		if k == "PUPPET_MAX_AGE" {
			return "soon"
		}
		return ""
	}
	if got := run(getenv, t.TempDir(), time.Now(), &stderr); got != 1 {
		t.Errorf("code = %d", got)
	}
	if !strings.Contains(stderr.String(), "PUPPET_MAX_AGE: ") {
		t.Errorf("stderr = %q", stderr.String())
	}
}
