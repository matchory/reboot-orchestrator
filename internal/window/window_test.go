package window

import (
	"reflect"
	"testing"
	"time"
)

func mustParse(t *testing.T, s string) Spec {
	t.Helper()
	sp, err := Parse(s)
	if err != nil {
		t.Fatalf("Parse(%q): %v", s, err)
	}
	return sp
}

func TestParse(t *testing.T) {
	good := []struct {
		in       string
		weekdays []time.Weekday
		h, m     int
		length   time.Duration
	}{
		{"01:00 3h", nil, 1, 0, 3 * time.Hour},
		{"Mon..Fri 23:00 4h", []time.Weekday{1, 2, 3, 4, 5}, 23, 0, 4 * time.Hour},
		{"Sat,Sun 02:30 90min", []time.Weekday{6, 0}, 2, 30, 90 * time.Minute},
		{"Mon..Wed,Fri 01:00 1h", []time.Weekday{1, 2, 3, 5}, 1, 0, time.Hour},
		{"Saturday 01:00 1h", []time.Weekday{6}, 1, 0, time.Hour},
		{"01:00 24h", nil, 1, 0, 24 * time.Hour},
	}
	for _, tc := range good {
		sp, err := Parse(tc.in)
		if err != nil {
			t.Errorf("Parse(%q): %v", tc.in, err)
			continue
		}
		if !reflect.DeepEqual(sp.Weekdays, tc.weekdays) || sp.Hour != tc.h || sp.Minute != tc.m || sp.Length != tc.length || sp.Raw != tc.in {
			t.Errorf("Parse(%q) = %+v", tc.in, sp)
		}
	}
	for _, in := range []string{"25:00 1h", "01:60 1h", "01:00 0", "01:00 25h", "Funday 01:00 1h", "", "01:00"} {
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse(%q): want error", in)
		}
	}
}

func utc(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, time.UTC)
}

func TestCurrentInside(t *testing.T) {
	occ, ok := Current([]Spec{mustParse(t, "01:00 3h")}, time.UTC, utc(2026, 11, 29, 2, 0))
	if !ok || !occ.Start.Equal(utc(2026, 11, 29, 1, 0)) || !occ.End.Equal(utc(2026, 11, 29, 4, 0)) {
		t.Errorf("got %+v, %v", occ, ok)
	}
}

func TestCurrentOutside(t *testing.T) {
	if _, ok := Current([]Spec{mustParse(t, "01:00 3h")}, time.UTC, utc(2026, 11, 29, 5, 0)); ok {
		t.Error("want no occurrence")
	}
}

func TestCurrentCrossesMidnight(t *testing.T) {
	sp := []Spec{mustParse(t, "Fri 23:00 4h")}
	// 2026-11-27 is a Friday.
	occ, ok := Current(sp, time.UTC, utc(2026, 11, 28, 1, 30))
	if !ok || !occ.Start.Equal(utc(2026, 11, 27, 23, 0)) {
		t.Errorf("got %+v, %v", occ, ok)
	}
	if _, ok := Current(sp, time.UTC, utc(2026, 11, 28, 23, 30)); ok {
		t.Error("Saturday 23:30 must be outside")
	}
}

func TestCurrentWeekdayOfStart(t *testing.T) {
	// 2026-11-30 is a Monday.
	if _, ok := Current([]Spec{mustParse(t, "Mon 23:00 2h")}, time.UTC, utc(2026, 12, 1, 0, 30)); !ok {
		t.Error("Tuesday 00:30 belongs to the Monday window")
	}
}

func TestCurrentLatestEnd(t *testing.T) {
	specs := []Spec{mustParse(t, "01:00 2h"), mustParse(t, "00:30 5h")}
	occ, ok := Current(specs, time.UTC, utc(2026, 11, 29, 2, 0))
	if !ok || !occ.End.Equal(utc(2026, 11, 29, 5, 30)) || occ.Spec.Raw != "00:30 5h" {
		t.Errorf("got %+v, %v", occ, ok)
	}
}

func TestCurrentDST(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	now := time.Date(2026, 3, 29, 3, 45, 0, 0, loc)
	occ, ok := Current([]Spec{mustParse(t, "02:30 1h")}, loc, now)
	want := time.Date(2026, 3, 29, 3, 30, 0, 0, loc)
	if !ok || !occ.Start.Equal(want) || !occ.End.Equal(want.Add(time.Hour)) {
		t.Errorf("got %+v, %v", occ, ok)
	}
}

func TestOnCalendar(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	if got := OnCalendar(mustParse(t, "Mon..Fri 01:00 3h"), berlin); got != "Mon..Fri *-*-* 01:00:00 Europe/Berlin" {
		t.Errorf("got %q", got)
	}
	if got := OnCalendar(mustParse(t, "01:00 3h"), time.UTC); got != "*-*-* 01:00:00 UTC" {
		t.Errorf("got %q", got)
	}
}

func TestDefaultRandomizedDelay(t *testing.T) {
	specs := []Spec{mustParse(t, "01:00 3h"), mustParse(t, "01:00 2h")}
	if got := DefaultRandomizedDelay(specs, 30*time.Minute+40*time.Second); got != time.Hour+29*time.Minute+20*time.Second {
		t.Errorf("got %v", got)
	}
	if got := DefaultRandomizedDelay([]Spec{mustParse(t, "01:00 20min")}, 30*time.Minute); got != 0 {
		t.Errorf("got %v", got)
	}
}

func TestParseWeekdayWrap(t *testing.T) {
	sp := mustParse(t, "Sat..Mon 01:00 1h")
	if !reflect.DeepEqual(sp.Weekdays, []time.Weekday{6, 0, 1}) {
		t.Errorf("got %v", sp.Weekdays)
	}
}

func TestOnCalendarWeekdayNormalisation(t *testing.T) {
	for in, want := range map[string]string{
		"Sat..Mon 01:00 1h":     "Mon,Sat,Sun *-*-* 01:00:00 UTC",
		"Sat,Sun 01:00 1h":      "Sat,Sun *-*-* 01:00:00 UTC",
		"Mon..Wed,Fri 01:00 1h": "Mon..Wed,Fri *-*-* 01:00:00 UTC",
	} {
		if got := OnCalendar(mustParse(t, in), time.UTC); got != want {
			t.Errorf("OnCalendar(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOnCalendarNilLocation(t *testing.T) {
	if got := OnCalendar(mustParse(t, "01:00 1h"), nil); got != "*-*-* 01:00:00 UTC" {
		t.Errorf("got %q", got)
	}
}

func TestCurrentNilLocation(t *testing.T) {
	occ, ok := Current([]Spec{mustParse(t, "01:00 3h")}, nil, utc(2026, 11, 29, 2, 0))
	if !ok || !occ.Start.Equal(utc(2026, 11, 29, 1, 0)) {
		t.Errorf("got %+v, %v", occ, ok)
	}
}

func TestNext(t *testing.T) {
	// 2026-11-29 is a Sunday.
	t.Run("later today", func(t *testing.T) {
		occ, ok := Next([]Spec{mustParse(t, "03:00 1h")}, time.UTC, utc(2026, 11, 29, 1, 0))
		if !ok || !occ.Start.Equal(utc(2026, 11, 29, 3, 0)) || !occ.End.Equal(utc(2026, 11, 29, 4, 0)) {
			t.Errorf("got %+v, %v", occ, ok)
		}
	})
	t.Run("tomorrow when today's start has passed", func(t *testing.T) {
		occ, ok := Next([]Spec{mustParse(t, "01:00 3h")}, time.UTC, utc(2026, 11, 29, 2, 0))
		if !ok || !occ.Start.Equal(utc(2026, 11, 30, 1, 0)) {
			t.Errorf("got %+v, %v", occ, ok)
		}
	})
	t.Run("start exactly now is not next", func(t *testing.T) {
		occ, ok := Next([]Spec{mustParse(t, "01:00 3h")}, time.UTC, utc(2026, 11, 29, 1, 0))
		if !ok || !occ.Start.Equal(utc(2026, 11, 30, 1, 0)) {
			t.Errorf("got %+v, %v", occ, ok)
		}
	})
	t.Run("weekday", func(t *testing.T) {
		occ, ok := Next([]Spec{mustParse(t, "Wed 23:00 4h")}, time.UTC, utc(2026, 11, 29, 12, 0))
		if !ok || !occ.Start.Equal(utc(2026, 12, 2, 23, 0)) || !occ.End.Equal(utc(2026, 12, 3, 3, 0)) {
			t.Errorf("got %+v, %v", occ, ok)
		}
	})
	t.Run("same weekday next week", func(t *testing.T) {
		occ, ok := Next([]Spec{mustParse(t, "Sun 01:00 1h")}, time.UTC, utc(2026, 11, 29, 2, 0))
		if !ok || !occ.Start.Equal(utc(2026, 12, 6, 1, 0)) {
			t.Errorf("got %+v, %v", occ, ok)
		}
	})
	t.Run("earliest of several", func(t *testing.T) {
		specs := []Spec{mustParse(t, "05:00 1h"), mustParse(t, "03:00 1h")}
		occ, ok := Next(specs, time.UTC, utc(2026, 11, 29, 1, 0))
		if !ok || occ.Spec.Raw != "03:00 1h" {
			t.Errorf("got %+v, %v", occ, ok)
		}
	})
	t.Run("none", func(t *testing.T) {
		if _, ok := Next(nil, time.UTC, utc(2026, 11, 29, 1, 0)); ok {
			t.Error("want none")
		}
	})
	t.Run("DST", func(t *testing.T) {
		loc, err := time.LoadLocation("Europe/Berlin")
		if err != nil {
			t.Skip(err)
		}
		now := time.Date(2026, 3, 28, 12, 0, 0, 0, loc)
		occ, ok := Next([]Spec{mustParse(t, "02:30 1h")}, loc, now)
		// 02:30 does not exist on spring-forward day; the window starts at 03:30 CEST.
		if !ok || !occ.Start.Equal(utc(2026, 3, 29, 1, 30)) || occ.Start.In(loc).Hour() != 3 || occ.Start.In(loc).Minute() != 30 ||
			!occ.End.Equal(utc(2026, 3, 29, 2, 30)) {
			t.Errorf("got %+v, %v", occ, ok)
		}
	})
	t.Run("before a window that crosses midnight", func(t *testing.T) {
		// 2026-11-27 is a Friday.
		occ, ok := Next([]Spec{mustParse(t, "Fri 23:00 4h")}, time.UTC, utc(2026, 11, 27, 20, 0))
		if !ok || !occ.Start.Equal(utc(2026, 11, 27, 23, 0)) || !occ.End.Equal(utc(2026, 11, 28, 3, 0)) {
			t.Errorf("got %+v, %v", occ, ok)
		}
	})
	t.Run("inside a window that crosses midnight", func(t *testing.T) {
		occ, ok := Next([]Spec{mustParse(t, "Fri 23:00 4h")}, time.UTC, utc(2026, 11, 28, 1, 0))
		if !ok || !occ.Start.Equal(utc(2026, 12, 4, 23, 0)) {
			t.Errorf("got %+v, %v", occ, ok)
		}
	})
}
