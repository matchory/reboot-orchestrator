package main

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Summary is what the check needs from last_run_summary.yaml.
type Summary struct {
	LastRun         int64
	Failed          int64
	FailedToRestart int64
	Failure         int64
}

// parseSummary reads the subset of YAML Puppet writes: top-level "key:" lines
// with two-space-indented "key: value" scalars beneath them. Anything it
// cannot place is an error, so a damaged file never reads as a clean run.
func parseSummary(r io.Reader) (Summary, error) {
	sections := map[string]map[string]string{}
	var cur map[string]string
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimRight(sc.Text(), " \r")
		switch {
		case line == "" || line == "---" || strings.HasPrefix(line, "#"):
		case strings.Contains(line[:len(line)-len(strings.TrimLeft(line, " \t"))], "\t"):
			return Summary{}, fmt.Errorf("line %d: tab indentation", n)
		case !strings.HasPrefix(line, " "):
			key, val, ok := strings.Cut(line, ":")
			if !ok || strings.TrimSpace(val) != "" {
				return Summary{}, fmt.Errorf("line %d: expected a section header", n)
			}
			cur = map[string]string{}
			sections[key] = cur
		case strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && cur != nil:
			key, val, ok := strings.Cut(strings.TrimPrefix(line, "  "), ":")
			if !ok {
				return Summary{}, fmt.Errorf("line %d: expected key: value", n)
			}
			cur[key] = strings.TrimSpace(val)
		default:
			return Summary{}, fmt.Errorf("line %d: unexpected indentation", n)
		}
	}
	if err := sc.Err(); err != nil {
		return Summary{}, err
	}
	var s Summary
	for _, f := range []struct {
		section, key string
		dst          *int64
	}{
		{"time", "last_run", &s.LastRun},
		{"resources", "failed", &s.Failed},
		{"resources", "failed_to_restart", &s.FailedToRestart},
		{"events", "failure", &s.Failure},
	} {
		v, ok := sections[f.section][f.key]
		if !ok {
			return Summary{}, fmt.Errorf("%s.%s is missing", f.section, f.key)
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return Summary{}, fmt.Errorf("%s.%s: %q is not a non-negative integer", f.section, f.key, v)
		}
		*f.dst = n
	}
	return s, nil
}
