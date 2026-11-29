package duration

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

var units = map[string]time.Duration{
	"us": time.Microsecond, "usec": time.Microsecond, "μs": time.Microsecond,
	"ms": time.Millisecond, "msec": time.Millisecond,
	"s": time.Second, "sec": time.Second, "second": time.Second, "seconds": time.Second,
	"m": time.Minute, "min": time.Minute, "minute": time.Minute, "minutes": time.Minute,
	"h": time.Hour, "hr": time.Hour, "hour": time.Hour, "hours": time.Hour,
	"d": 24 * time.Hour, "day": 24 * time.Hour, "days": 24 * time.Hour,
}

// Parse reads a systemd.time(7) time span: integers with optional
// units, concatenated; a bare number is seconds.
func Parse(s string) (time.Duration, error) {
	orig := s
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	var total time.Duration
	for s != "" {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 {
			return 0, fmt.Errorf("invalid duration %q", orig)
		}
		n, err := strconv.ParseInt(s[:i], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", orig, err)
		}
		s = strings.TrimLeft(s[i:], " \t")
		j := 0
		for j < len(s) && (s[j] < '0' || s[j] > '9') && s[j] != ' ' && s[j] != '\t' {
			j++
		}
		unit := time.Second
		if j > 0 {
			var ok bool
			if unit, ok = units[s[:j]]; !ok {
				return 0, fmt.Errorf("invalid duration %q: unknown unit %q", orig, s[:j])
			}
		}
		if n > int64((1<<63-1)/unit) || total > 1<<63-1-time.Duration(n)*unit {
			return 0, fmt.Errorf("duration %q overflows", orig)
		}
		total += time.Duration(n) * unit
		s = strings.TrimLeft(s[j:], " \t")
	}
	return total, nil
}

// Seconds renders d as systemd-style seconds, e.g. "1.5s".
func Seconds(d time.Duration) string { return strconv.FormatFloat(d.Seconds(), 'f', -1, 64) + "s" }

// CeilSeconds is d in whole seconds, rounded up.
func CeilSeconds(d time.Duration) int64 { return int64((d + time.Second - 1) / time.Second) }
