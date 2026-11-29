// Package window parses maintenance windows and finds the one that is open.
package window

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/duration"
)

// Spec is "[weekdays] HH:MM <duration>"; the weekday names the day the window starts.
type Spec struct {
	Weekdays []time.Weekday // empty: every day
	Hour     int
	Minute   int
	Length   time.Duration
	Raw      string
}

type Occurrence struct {
	Start, End time.Time
	Spec       Spec
}

var weekdayNames = map[string]time.Weekday{}

func init() {
	for d := time.Sunday; d <= time.Saturday; d++ {
		weekdayNames[strings.ToLower(d.String())] = d
		weekdayNames[strings.ToLower(d.String()[:3])] = d
	}
}

func Parse(s string) (Spec, error) {
	fields := strings.Fields(s)
	sp := Spec{Raw: s}
	if len(fields) > 0 && !strings.Contains(fields[0], ":") {
		days, err := parseWeekdays(fields[0])
		if err != nil {
			return Spec{}, fmt.Errorf("maintenance window %q: %w", s, err)
		}
		sp.Weekdays = days
		fields = fields[1:]
	}
	if len(fields) < 2 {
		return Spec{}, fmt.Errorf("maintenance window %q: want [weekdays] HH:MM <duration>", s)
	}
	h, m, ok := strings.Cut(fields[0], ":")
	var err1, err2 error
	sp.Hour, err1 = strconv.Atoi(h)
	sp.Minute, err2 = strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || len(h) != 2 || len(m) != 2 ||
		sp.Hour < 0 || sp.Hour > 23 || sp.Minute < 0 || sp.Minute > 59 {
		return Spec{}, fmt.Errorf("maintenance window %q: invalid time %q", s, fields[0])
	}
	d, err := duration.Parse(strings.Join(fields[1:], " "))
	if err != nil {
		return Spec{}, fmt.Errorf("maintenance window %q: %w", s, err)
	}
	if d <= 0 || d > 24*time.Hour {
		return Spec{}, fmt.Errorf("maintenance window %q: length must be above 0 and at most 24h", s)
	}
	sp.Length = d
	return sp, nil
}

func parseWeekdays(s string) ([]time.Weekday, error) {
	var out []time.Weekday
	for _, part := range strings.Split(s, ",") {
		from, to, isRange := strings.Cut(part, "..")
		a, ok := weekdayNames[strings.ToLower(from)]
		if !ok {
			return nil, fmt.Errorf("unknown weekday %q", from)
		}
		if !isRange {
			out = append(out, a)
			continue
		}
		b, ok := weekdayNames[strings.ToLower(to)]
		if !ok {
			return nil, fmt.Errorf("unknown weekday %q", to)
		}
		for d := a; ; d = (d + 1) % 7 {
			out = append(out, d)
			if d == b {
				break
			}
		}
	}
	return out, nil
}

func (s Spec) startsOn(d time.Weekday) bool {
	if len(s.Weekdays) == 0 {
		return true
	}
	for _, w := range s.Weekdays {
		if w == d {
			return true
		}
	}
	return false
}

// orUTC lets callers pass a nil location.
func orUTC(loc *time.Location) *time.Location {
	if loc == nil {
		return time.UTC
	}
	return loc
}

// Current returns the open occurrence; with several, the one that ends last.
func Current(specs []Spec, loc *time.Location, now time.Time) (Occurrence, bool) {
	loc = orUTC(loc)
	var best Occurrence
	found := false
	local := now.In(loc)
	for back := 0; back <= 1; back++ {
		day := local.AddDate(0, 0, -back)
		for _, sp := range specs {
			if !sp.startsOn(day.Weekday()) {
				continue
			}
			start := time.Date(day.Year(), day.Month(), day.Day(), sp.Hour, sp.Minute, 0, 0, loc)
			end := start.Add(sp.Length)
			if start.After(now) || !now.Before(end) {
				continue
			}
			if !found || end.After(best.End) {
				best, found = Occurrence{Start: start, End: end, Spec: sp}, true
			}
		}
	}
	return best, found
}

// Next returns the occurrence with the earliest start after now, looking at
// most 8 days ahead; windows repeat at least weekly.
func Next(specs []Spec, loc *time.Location, now time.Time) (Occurrence, bool) {
	loc = orUTC(loc)
	local := now.In(loc)
	var best Occurrence
	found := false
	for ahead := 0; ahead <= 8; ahead++ {
		day := local.AddDate(0, 0, ahead)
		for _, sp := range specs {
			if !sp.startsOn(day.Weekday()) {
				continue
			}
			start := time.Date(day.Year(), day.Month(), day.Day(), sp.Hour, sp.Minute, 0, 0, loc)
			if !start.After(now) {
				continue
			}
			if !found || start.Before(best.Start) {
				best, found = Occurrence{Start: start, End: start.Add(sp.Length), Spec: sp}, true
			}
		}
	}
	return best, found
}

// OnCalendar renders the window start as a systemd OnCalendar= expression.
func OnCalendar(s Spec, loc *time.Location) string {
	loc = orUTC(loc)
	days := ""
	if len(s.Weekdays) > 0 {
		days = weekdayList(s.Weekdays) + " "
	}
	return fmt.Sprintf("%s*-*-* %02d:%02d:00 %s", days, s.Hour, s.Minute, loc)
}

// weekdayList emits Monday-first runs; three or more consecutive days become a range.
func weekdayList(days []time.Weekday) string {
	var set [7]bool
	for _, d := range days {
		set[(d+6)%7] = true // Monday = 0
	}
	name := func(i int) string { return time.Weekday((i + 1) % 7).String()[:3] }
	var parts []string
	for i := 0; i < 7; {
		if !set[i] {
			i++
			continue
		}
		j := i
		for j+1 < 7 && set[j+1] {
			j++
		}
		switch {
		case j-i >= 2:
			parts = append(parts, name(i)+".."+name(j))
		case j == i+1:
			parts = append(parts, name(i), name(j))
		default:
			parts = append(parts, name(i))
		}
		i = j + 1
	}
	return strings.Join(parts, ",")
}

// DefaultRandomizedDelay is the shortest window length minus reserve, at least 0.
func DefaultRandomizedDelay(specs []Spec, reserve time.Duration) time.Duration {
	if len(specs) == 0 {
		return 0
	}
	shortest := specs[0].Length
	for _, sp := range specs[1:] {
		shortest = min(shortest, sp.Length)
	}
	return max(shortest-reserve, 0)
}
