package config

import (
	"testing"
	"time"
)

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"40s":     40 * time.Second,
		"5min":    5 * time.Minute,
		"1h30min": 90 * time.Minute,
		"30":      30 * time.Second,
		"2 h":     2 * time.Hour,
		"1d":      24 * time.Hour,
		"250ms":   250 * time.Millisecond,
		"0":       0,
	} {
		got, err := ParseDuration(in)
		if err != nil || got != want {
			t.Errorf("ParseDuration(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"x", "", "5parsecs", "-5s", "1.5h", "99999999999999d"} {
		if _, err := ParseDuration(in); err == nil {
			t.Errorf("ParseDuration(%q): want error", in)
		}
	}
}
