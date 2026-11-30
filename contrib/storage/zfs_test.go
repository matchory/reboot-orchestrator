package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeZpool is a zpool that prints out and exits with code.
func fakeZpool(t *testing.T, out string, code int, sleep bool) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "zpool")
	script := "#!/bin/sh\n"
	if sleep {
		script += "sleep 10\n"
	}
	script += "cat <<'OUT'\n" + out + "OUT\nexit " + itoa(code) + "\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func itoa(n int) string { return string(rune('0' + n)) }

const zOnline = `  pool: tank
 state: ONLINE
  scan: scrub repaired 0B in 01:02:03 with 0 errors on Sun Nov  8 01:26:04 2026
config:

	NAME        STATE     READ WRITE CKSUM
	tank        ONLINE       0     0     0

errors: No known data errors
`

const zScrub = `  pool: tank
 state: ONLINE
  scan: scrub in progress since Sun Nov 29 00:24:01 2026
	1.20T / 3.10T scanned at 450M/s, 700G / 3.10T issued at 260M/s
config:

errors: No known data errors
`

const zResilver = `  pool: tank
 state: DEGRADED
status: One or more devices is currently being resilvered.
  scan: resilver in progress since Sun Nov 29 00:24:01 2026
config:

errors: No known data errors
`

const zDegraded = `  pool: tank
 state: ONLINE
  scan: none requested
config:

errors: No known data errors

  pool: rpool
 state: DEGRADED
status: One or more devices could not be used.
  scan: scrub repaired 0B in 00:10:00 with 0 errors on Sun Nov  8 00:34:00 2026
config:

errors: No known data errors
`

func TestZFSOnlinePasses(t *testing.T) {
	code, reason := checkZFS(t.Context(), fakeZpool(t, zOnline, 0, false), time.Second)
	want(t, code, reason, 0, "")
}

func TestZFSScrubPasses(t *testing.T) {
	code, reason := checkZFS(t.Context(), fakeZpool(t, zScrub, 0, false), time.Second)
	want(t, code, reason, 0, "")
}

func TestZFSResilverDefers(t *testing.T) {
	code, reason := checkZFS(t.Context(), fakeZpool(t, zResilver, 0, false), time.Second)
	want(t, code, reason, 75, "tank: resilvering")
}

func TestZFSDegradedFails(t *testing.T) {
	code, reason := checkZFS(t.Context(), fakeZpool(t, zDegraded, 0, false), time.Second)
	want(t, code, reason, 1, "rpool: DEGRADED")
}

func TestZFSNoPoolsPasses(t *testing.T) {
	code, reason := checkZFS(t.Context(), fakeZpool(t, "no pools available\n", 0, false), time.Second)
	want(t, code, reason, 0, "")
}

func TestZFSHangFails(t *testing.T) {
	code, reason := checkZFS(t.Context(), fakeZpool(t, zOnline, 0, true), 100*time.Millisecond)
	want(t, code, reason, 1, "zpool status: no answer within 100ms")
}

func TestZFSErrorFails(t *testing.T) {
	code, _ := checkZFS(t.Context(), fakeZpool(t, "cannot open\n", 1, false), time.Second)
	if code != 1 {
		t.Fatalf("code %d", code)
	}
}

func TestNoZpoolPasses(t *testing.T) {
	code, reason := checkZFS(t.Context(), "", time.Second)
	want(t, code, reason, 0, "")
}

const zFaultedAndResilver = `  pool: tank
 state: DEGRADED
  scan: resilver in progress since Sun Nov 29 00:24:01 2026
config:

  pool: cold
 state: FAULTED
  scan: none requested
config:
`

func TestZFSFaultedBeatsResilverElsewhere(t *testing.T) {
	code, reason := checkZFS(t.Context(), fakeZpool(t, zFaultedAndResilver, 0, false), time.Second)
	want(t, code, reason, 1, "cold: FAULTED")
}

func TestZFSDraidRebuildDefers(t *testing.T) {
	for _, scan := range []string{
		"resilver (draid1:1s-0) in progress since Sun Nov 29 00:24:01 2026",
		"rebuild in progress since Sun Nov 29 00:24:01 2026",
	} {
		out := "  pool: tank\n state: DEGRADED\n  scan: " + scan + "\nconfig:\n"
		code, reason := checkZFS(t.Context(), fakeZpool(t, out, 0, false), time.Second)
		want(t, code, reason, 75, "tank: resilvering")
	}
}
