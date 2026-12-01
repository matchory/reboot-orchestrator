---
title: rebootctl
description: Every rebootctl command, its flags, what it changes and when it refuses.
category: reference
tags: [rebootctl, cli, commands]
---

# rebootctl

`rebootctl` is the command of reboot-orchestrator, installed as `/usr/bin/rebootctl`. Every command needs root.
Commands that change state take the run lock (`/run/reboot-orchestrator/run.lock`) and refuse, without waiting,
while a run or a health check holds it.

## `run`

```text
rebootctl run [--dry-run] [--ignore-maintenance-window]
```

Reboots the host if it needs one and every gate passes ([How a run works](../explanation/how-a-run-works.md)).
`reboot-orchestrator.timer` starts it in each maintenance window. Exits non-zero only for the outcome `failed`.

| Flag | Effect |
| --- | --- |
| `--dry-run` | Runs every gate up to the maintenance window, preconditions included, with `REBOOT_ORCHESTRATOR_DRY_RUN=1`; lists the hooks per phase with their descriptions and those a false condition skips; prints `would reboot` or why not. Changes nothing. |
| `--ignore-maintenance-window` | Skips the window gate and doesn't retry temporary failures: for a reboot started by hand. |

Outcomes:

| Outcome | Meaning |
| --- | --- |
| `rebooting` | The reboot was started. |
| `not_required` | No reboot required. |
| `paused` | An operator paused the host. |
| `blocked` | A gate said no for this window: a failed precondition, an invalid hook, `RequireHooks=` not met, outside every window, a restore still pending, or the fleet lock still held from the last reboot. |
| `window_closed` | A temporary failure kept retrying until the cutoff. |
| `failed` | An invalid configuration, a failed drain or stop, a refused reboot. |

Each run logs one journal entry with the fields `REBOOT_ORCHESTRATOR_OUTCOME` and `REBOOT_ORCHESTRATOR_REASON`.

## `restore`

```text
rebootctl restore
```

Runs the pending restores, most recent drain first; `reboot-orchestrator-restore.service` runs it after a boot.
Refuses while a run is in progress (that run restores its own drains), not while a health check runs.

## `health-check`

```text
rebootctl health-check
```

The check after a boot; `reboot-orchestrator-health-check.service` runs it. It fails if the boot ID equals the one
recorded at the reboot, waits for pending restores, checks for failed units (`FailOnFailedUnits=`) and runs the health
hooks, retrying every 15 seconds until `HealthCheckSec`, waits up to 2 minutes for NTP sync before recording success,
then holds `LockReleaseDelaySec` and releases the fleet lock.

## `status`

```text
rebootctl status
```

Shows the timer's state, whether the host is paused and why, whether a reboot is required and since when, the
maintenance window, pending restores, the last run's outcome and reason, and whether the host holds the fleet lock.
An invalid configuration is reported first.

## `pause`, `unpause`

```text
rebootctl pause --reason <text>
rebootctl unpause
```

Holds an enabled host: runs end `paused` until `unpause`. The hold is a state file, out of reach of configuration
management, which would re-enable a disabled timer.

## `release-lock`

```text
rebootctl release-lock [--forget]
```

Releases the fleet lock on the FleetLock server, then clears the local record. `--forget` clears only the local
record, without asking the server, and warns that a server-side lock, if any, stays held. Refuses while a run or a
health check is in progress.

## `forget-drain`

```text
rebootctl forget-drain <hook>
rebootctl forget-drain --all
```

Removes drain records without running their restore, with a warning: for a restore that can never succeed. What the
drain took stays drained. Refuses while a run or a health check is in progress.

## `verify`

```text
rebootctl verify [path...]
```

Checks the merged configuration and every hook, like `systemd-analyze verify`, and prints `ok` or each error. With
paths, checks those files on their own.

## `cat`

```text
rebootctl cat <hook>
```

Prints the merged hook with its drop-ins, like `systemctl cat`.

## `metrics`

```text
rebootctl metrics
```

Writes `reboot-orchestrator-status.prom`; `reboot-orchestrator-metrics.timer` runs it hourly. Does nothing without
`TextfileDirectory=`.

## `defer-while-active`

```text
rebootctl defer-while-active <glob>...
```

A ready-made precondition: exits 75 while a unit matching one of the globs is active or activating, naming it in the
reason, 1 when systemd can't list units, 0 otherwise.

```ini
[Hook]
Description=No backup is running
Phase=precondition
ExecStart=/usr/bin/rebootctl defer-while-active 'backup-*.service'
```

## `test-hook`

```text
rebootctl test-hook <hook> [--restore [--after-boot]]
```

Runs one hook's `ExecStart=` as a run would: merged with its drop-ins, its conditions checked, as the same transient
unit with the same environment, `$STATE_DIRECTORY` and timeout. Prints `pass`, `temporary failure: <reason>` or
`failure: <reason>` and exits 0, 75 or 1 to match. A false condition prints the skip and exits 0.

| Flag | Effect |
| --- | --- |
| `--restore` | Runs a drain's `ExecRestore=` instead, with `REBOOT_ORCHESTRATOR_RESTORE=aborted`. |
| `--after-boot` | With `--restore`: `REBOOT_ORCHESTRATOR_RESTORE=after-boot`. |

It records nothing: a drain it runs stays in effect until its restore runs, and it says so, also after a drain that
didn't pass. It takes a target member by its unit name, refuses stop hooks and `--restore` for anything but a drain,
refuses a hook with a pending real restore (run `restore` instead), and refuses while a run or a health check is in
progress.
