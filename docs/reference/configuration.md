---
title: Configuration
description: Every key of reboot-orchestrator.conf, its default, and how files and drop-ins combine.
category: reference
tags: [configuration, keys, drop-ins]
---

# Configuration

reboot-orchestrator reads its configuration the way systemd reads `journald.conf`: built-in defaults, then
`/etc/reboot-orchestrator/reboot-orchestrator.conf`, then drop-ins. The package installs that file with every key
commented out at its default ([`packaging/reboot-orchestrator.conf`](../../packaging/reboot-orchestrator.conf)).

Unknown keys and values that don't parse are errors: a `run` with an invalid configuration ends `failed` and reboots
nothing, and [`rebootctl verify`](commands.md#verify) names the error. Durations are systemd time spans (`40s`,
`5min`, `1h 30min`), as in systemd.time(7).

## Files and drop-ins

Files named `*.conf` in these directories are read after the main file:

1. `/etc/reboot-orchestrator/reboot-orchestrator.conf.d/`
2. `/run/reboot-orchestrator/reboot-orchestrator.conf.d/`
3. `/usr/lib/reboot-orchestrator/reboot-orchestrator.conf.d/`

They are sorted by file name across all three directories. A file in an earlier directory hides a file of the same
name in a later one, so an administrator can override or, with an empty file, disable a vendor drop-in.

Later assignments win. An empty assignment (`CutoffSec=`) resets a key to its default. The repeatable keys,
`MaintenanceWindow=`, `RequireHooks=` and `Path=`, work like list settings in systemd: the first assignment replaces
the default, later ones add to the list, and an empty assignment clears it.

## `[Reboot]`

### `MaintenanceWindow=`

| Repeatable | Default |
| --- | --- |
| yes | `01:00 3h` |

`[weekdays] HH:MM <duration>`: when a run may start, and for how long. Weekdays are written as in systemd.time(7)
(`Mon..Fri`, `Sat,Sun`) and name the day the window starts, so `Fri 23:00 4h` runs into Saturday. Windows may cross
midnight; without weekdays a window opens every day.

A generator turns each window's start into an `OnCalendar=` line of `reboot-orchestrator.timer`, with
`RandomizedDelaySec=` and `AccuracySec=1s`; changes take effect on `systemctl daemon-reload`. With an invalid
configuration the generator falls back to a daily start at 00:00 UTC, so the run still starts and reports the error.
The timer is not `Persistent=`: a host that was off during its window waits for the next one.

A run belongs to the window it started in. It ends `blocked` when it started outside every window (unless started
with `--ignore-maintenance-window`), and `window_closed` when it kept retrying until less than `CutoffSec` was left.
How to pick windows: [Choose maintenance windows](../guides/choose-maintenance-windows.md).

### `TimeZone=`

| Default |
| --- |
| `UTC` |

The IANA zone the windows are in. `Local` is rejected, because it depends on the host. A window's start is
wall-clock time in this zone and its length is absolute time, so on a day the clocks change the start moves with the
clock and the window ends an hour earlier or later by the clock.

### `RandomizedDelaySec=`

| Default |
| --- |
| the shortest window, minus `CutoffSec`, minus `[Timeouts] PreconditionSec`, at least 0 |

Spreads the timer's start over this span, so hosts with the same window don't all start at once. The default leaves
room for the preconditions and the drains even at the latest start.

### `RetryIntervalSec=`

| Default |
| --- |
| `5min` |

The wait after a temporary failure (a hook's exit 75, a shutdown inhibitor, a busy fleet lock) before the run tries
again. Must be positive.

### `CutoffSec=`

| Default |
| --- |
| `[Timeouts] DrainSec` + `PreRebootDelaySec` |

Drains start only if at least this much of the window is left. A run that retries until less is left ends
`window_closed`.

### `PreRebootDelaySec=`

| Default |
| --- |
| `40s` |

The pause after the drains and before the stops. The announce metric is written when it starts, so monitoring sees
the reboot coming.

### `RequireHooks=`

| Repeatable | Default |
| --- | --- |
| yes | empty |

Space-separated phases (`precondition`, `drain`, `stop`, `health`) that must have at least one hook or target member.
A run that finds none ends `blocked`, so a host whose hooks went missing doesn't reboot unprotected.

## `[RebootSentinel]`

### `Path=`

| Repeatable | Default |
| --- | --- |
| yes | `/run/reboot-required` |

A reboot is required if any of these paths exists. Debian and Ubuntu create `/run/reboot-required` when an upgrade
needs a reboot.

### `Command=`

| Default |
| --- |
| empty |

Runs only when no `Path=` exists. Exit 0: a reboot is required. Exit 1: none is. Anything else is an error: the run
ends `failed` and nothing reboots. A tool with other exit codes needs a wrapper: `dnf needs-restarting -r`, for one,
exits 1 both when a reboot is needed and on errors. Same command-line syntax as a hook's
[`ExecStart=`](hook-files.md#execstart).

## `[Timeouts]`

### `PreconditionSec=`, `DrainSec=`, `HealthSec=`

| Key | Default | Bounds |
| --- | --- | --- |
| `PreconditionSec=` | `5min` | one precondition hook or target member |
| `DrainSec=` | `30min` | one drain or restore; also the wait for units to start again after an aborted stop |
| `HealthSec=` | `1min` | one health hook or target member |

Ceilings: a hook's own [`TimeoutSec=`](hook-files.md#timeoutsec) may shorten them, not exceed them. Must be positive.

### `HealthCheckSec=`

| Default |
| --- |
| `10min` |

How long the restores and the health check after a boot keep retrying before they fail. Must be positive.

## `[HealthCheck]`

### `FailOnFailedUnits=`

| Default |
| --- |
| `yes` |

`yes`: any failed unit on the host fails the health check, except reboot-orchestrator's own transient units.

## `[FleetLock]`

### `URL=`

| Default |
| --- |
| empty: no fleet lock |

Base URL of a FleetLock server. The lock is taken before the drains and released only after a passed health check.
Any answer other than HTTP 200 is a temporary failure, retried until the cutoff: the protocol can't tell a busy lock
from a server error. The node id sent to the server is derived from `/etc/machine-id` the way Zincati derives its
own, an application-specific id, so the machine id itself is not disclosed. See
[The fleet lock](../explanation/fleet-lock.md).

### `Group=`

| Default | Pattern |
| --- | --- |
| `default` | `^[a-zA-Z0-9.-]+$` |

The lock group. The number of slots per group is set on the server.

### `LockReleaseDelaySec=`

| Default |
| --- |
| `0` |

How long to keep the lock after the health check passes, before releasing it.

## `[Metrics]`

### `TextfileDirectory=`

| Default |
| --- |
| empty: no metrics |

node_exporter's textfile collector directory. Empty, or a directory that doesn't exist: no metrics files are written.
The files and metrics: [Metrics](metrics.md).
