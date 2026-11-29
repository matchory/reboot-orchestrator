package duration

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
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
		got, err := Parse(in)
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"x", "", "5parsecs", "-5s", "1.5h", "99999999999999d"} {
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse(%q): want error", in)
		}
	}
}

func TestSeconds(t *testing.T) {
	if got := Seconds(1500 * time.Millisecond); got != "1.5s" {
		t.Errorf("Seconds: %q", got)
	}
	if got := CeilSeconds(time.Second + 1); got != 2 {
		t.Errorf("CeilSeconds: %d", got)
	}
}
