package hookexit

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFinishWritesReasonFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "reason")
	var stderr bytes.Buffer
	getenv := func(k string) string {
		if k == "REBOOT_ORCHESTRATOR_REASON_FILE" {
			return f
		}
		return ""
	}
	if got := Finish(TempFail, "busy now", getenv, &stderr); got != TempFail {
		t.Fatalf("code = %d, want %d", got, TempFail)
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if first, _, _ := strings.Cut(string(b), "\n"); first != "busy now" {
		t.Errorf("reason file first line = %q", first)
	}
	if !strings.Contains(stderr.String(), "busy now") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestFinishWithoutReasonFile(t *testing.T) {
	var stderr bytes.Buffer
	if got := Finish(Fail, "nope", func(string) string { return "" }, &stderr); got != Fail {
		t.Fatalf("code = %d", got)
	}
	if !strings.Contains(stderr.String(), "nope") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestFinishReasonFileFailureKeepsCode(t *testing.T) {
	var stderr bytes.Buffer
	getenv := func(string) string { return filepath.Join(t.TempDir(), "missing", "reason") }
	if got := Finish(Fail, "nope", getenv, &stderr); got != Fail {
		t.Fatalf("code = %d", got)
	}
	if !strings.Contains(stderr.String(), "reason file") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestFinishPassIsSilent(t *testing.T) {
	var stderr bytes.Buffer
	if got := Finish(Pass, "", func(string) string { return "" }, &stderr); got != Pass || stderr.Len() != 0 {
		t.Fatalf("code = %d, stderr = %q", got, stderr.String())
	}
}

func TestEnvDuration(t *testing.T) {
	tests := []struct {
		name    string
		val     string
		want    time.Duration
		wantErr bool
	}{
		{"unset", "", 2 * time.Hour, false},
		{"span", "90min", 90 * time.Minute, false},
		{"zero", "0", 0, true},
		{"negative", "-1s", 0, true},
		{"garbage", "soon", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := EnvDuration(func(string) string { return tt.val }, "X", 2*time.Hour)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
