# Configuration

reboot-orchestrator reads its configuration the way systemd reads
`journald.conf`: built-in defaults, then
`/etc/reboot-orchestrator/reboot-orchestrator.conf`, then drop-ins.

The package installs that file with every key commented out at its default
(the source is [`packaging/reboot-orchestrator.conf`](../packaging/reboot-orchestrator.conf);
the defaults themselves live in [`internal/config/config.go`](../internal/config/config.go)).
Uncomment what you change, or leave the file alone and use a drop-in.

Check a configuration before relying on it:

```sh
sudo reboot-orchestrator verify            # the merged config and every hook
sudo reboot-orchestrator verify my.conf    # one file on its own
```

Unknown keys and values that do not parse are errors. A `run` with an
invalid configuration ends with outcome `failed` and reboots nothing.

## Drop-ins

Files named `*.conf` in these directories are read after the main file:

1. `/etc/reboot-orchestrator/reboot-orchestrator.conf.d/`
2. `/run/reboot-orchestrator/reboot-orchestrator.conf.d/`
3. `/usr/lib/reboot-orchestrator/reboot-orchestrator.conf.d/`

They are sorted by file name across all three directories. A file in an
earlier directory hides a file of the same name in a later one, so an
administrator can override or (with an empty file) disable a vendor drop-in.

Later assignments win. An empty assignment (`CutoffSec=`) resets a key to its
default. The repeatable keys, `MaintenanceWindow=`, `RequireHooks=` and
`Path=`, work like list settings in systemd: the first assignment replaces the
default, later ones add to the list, and an empty assignment clears it.

Durations are systemd time spans (`40s`, `5min`, `1h 30min`), as in
systemd.time(7).

## Keys

### `[Reboot]`

| Key | Meaning |
|---|---|
| `MaintenanceWindow=` | Repeatable. `[weekdays] HH:MM <duration>`: when a reboot may start, and for how long. See below. |
| `TimeZone=` | IANA zone name the windows are in. Default `UTC`. `Local` is rejected, because it depends on the host. |
| `RandomizedDelaySec=` | Spreads the timer's start over this span, so hosts with the same window do not all start at once. Default: the shortest window minus `CutoffSec` minus `[Timeouts] PreconditionSec`, at least 0, so even the latest start leaves room for the preconditions and the drains. |
| `RetryIntervalSec=` | How long to wait after a temporary failure (exit 75, an inhibitor, a busy fleet lock) before trying again. Must be positive. |
| `CutoffSec=` | Drains start only if at least this much of the window is left. Default: `[Timeouts] DrainSec` plus `PreRebootDelaySec`. |
| `PreRebootDelaySec=` | Pause after the drains and before the stops, after the announce metric is written, so monitoring sees the reboot coming. |
| `RequireHooks=` | Space-separated phases (`precondition`, `drain`, `stop`, `health`) that must have at least one hook or target member. A run that finds none ends `blocked`. Use it so a host whose hooks went missing does not reboot unprotected. |

### `[RebootSentinel]`

| Key | Meaning |
|---|---|
| `Path=` | Repeatable. A reboot is required if any of these paths exists. Default `/run/reboot-required`, which Debian and Ubuntu create. |
| `Command=` | Runs only when no `Path=` exists. Exit 0: a reboot is required. Exit 1: none is. Anything else is an error: the run ends `failed` and nothing reboots. A tool with other exit codes needs a wrapper (`dnf needs-restarting -r`, for one, exits 1 both when a reboot is needed and on errors). Same command-line syntax as hook commands. |

### `[Timeouts]`

| Key | Meaning |
|---|---|
| `PreconditionSec=` | Longest a precondition may run. |
| `DrainSec=` | Longest a drain or a restore may run. Also bounds the wait for units to start again after an aborted stop. |
| `HealthSec=` | Longest one health hook or unit may run. |
| `HealthCheckSec=` | How long the restores and the health check after boot keep retrying before they fail. |

The first three are ceilings: a hook's own `TimeoutSec=` may shorten them but
not exceed them. All must be positive.

### `[HealthCheck]`

| Key | Meaning |
|---|---|
| `FailOnFailedUnits=` | `yes` (default): any failed unit on the host fails the health check, except reboot-orchestrator's own transient units. |

### `[FleetLock]`

| Key | Meaning |
|---|---|
| `URL=` | Base URL of a FleetLock server. Empty (default): no fleet lock. |
| `Group=` | Lock group, matching `^[a-zA-Z0-9.-]+$`. Default `default`. The number of slots per group is set on the server. |
| `LockReleaseDelaySec=` | Hold the lock this long after the health check passes, before releasing it. |

The node id sent to the server is derived from `/etc/machine-id` the way
Zincati derives its own (an application-specific id, so the machine id itself
is not disclosed). The lock is taken before the drains and released only
after a passed health check. Any answer other than HTTP 200 is a temporary
failure, retried until the cutoff: the protocol cannot tell a busy lock from
a server error.

### `[Metrics]`

| Key | Meaning |
|---|---|
| `TextfileDirectory=` | node_exporter's textfile collector directory. Empty (default), or a directory that does not exist: no metrics are written. See [operations](operations.md#metrics). |

## Maintenance windows

A window is a start time, optionally limited to some weekdays, and a length:

```ini
[Reboot]
MaintenanceWindow=Mon..Thu 01:00 3h
MaintenanceWindow=Sat,Sun 03:00 5h
TimeZone=Europe/Berlin
```

Weekdays are written as in systemd.time(7) and name the day the window
*starts*: `Fri 23:00 4h` runs into Saturday morning. Windows may cross
midnight. Without weekdays a window opens every day.

A generator turns each window's start into an `OnCalendar=` line of
`reboot-orchestrator.timer`, with `RandomizedDelaySec=` and `AccuracySec=1s`.
Changes take effect on `systemctl daemon-reload`, as with `/etc/fstab`.
`systemctl list-timers reboot-orchestrator.timer` shows the next start. If the
configuration is invalid, the generator falls back to a daily start at 00:00
UTC, so the run still starts and reports the error instead of the timer
silently not loading.

A run belongs to the window it started in. It ends `blocked` if it started
outside every window (unless started with `--ignore-maintenance-window`), and
`window_closed` if it kept retrying until less than `CutoffSec` was left. The
timer is not `Persistent=`: a host that was off during its window waits for
the next one.

### Daylight saving time

A window's start is wall-clock time in `TimeZone`; its length is absolute
time. On the day the clocks change, the start moves with the clock, and a
window spanning the change ends an hour earlier or later by the clock. Keep
window starts out of the hour the clocks skip or repeat, or use
`TimeZone=UTC`, if that matters.
