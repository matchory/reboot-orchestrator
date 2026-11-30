# Operations

## What a host is doing

```sh
sudo reboot-orchestrator status
```

shows the timer's state, whether the host is paused (and why), whether a
reboot is required (and since when), the maintenance window, pending
restores, the last run's outcome and reason, and whether the host holds the
fleet lock. An invalid configuration is reported first.

```sh
sudo reboot-orchestrator run --dry-run
```

runs every gate up to the maintenance window, preconditions included, lists
the hooks per phase in order (and those a false condition skips), and says
"would reboot" or why not. It changes nothing.

### Run outcomes

Each run ends with one outcome:

| Outcome | Meaning |
|---|---|
| `rebooting` | The reboot was started. |
| `not_required` | No reboot required. |
| `paused` | An operator paused the host. |
| `blocked` | A gate said no for this window: a failed precondition, an invalid hook, `RequireHooks=` not met, outside every window, a restore still pending, or the fleet lock still held from the last reboot. |
| `window_closed` | A temporary failure kept retrying until the cutoff. |
| `failed` | Something went wrong: an invalid configuration, a failed drain or stop, a refused reboot. |

`run` exits non-zero only for `failed`, so `reboot-orchestrator.service` fails
only on real failures. Each run logs one journal entry with the fields
`REBOOT_ORCHESTRATOR_OUTCOME` and `REBOOT_ORCHESTRATOR_REASON`:

```sh
journalctl -o verbose REBOOT_ORCHESTRATOR_OUTCOME=blocked
```

Hook output is in the journal under the hooks' transient units
(`journalctl -u 'reboot-orchestrator-*'`), restores after boot under
`reboot-orchestrator-restore.service`, and the health check under
`reboot-orchestrator-health-check.service`.

## Metrics

With `[Metrics] TextfileDirectory=` set to node_exporter's textfile collector
directory, three files are written there atomically:

| File | Written by |
|---|---|
| `reboot-orchestrator-run.prom` | each `run` |
| `reboot-orchestrator-health-check.prom` | each `health-check` |
| `reboot-orchestrator-status.prom` | `reboot-orchestrator-metrics.timer`, hourly |

| Metric | Meaning |
|---|---|
| `reboot_orchestrator_enabled` | The timer is enabled and active (0/1). |
| `reboot_orchestrator_paused` | Paused (0/1). |
| `reboot_orchestrator_reboot_required` | The sentinel says a reboot is required (0/1). |
| `reboot_orchestrator_reboot_required_since_timestamp_seconds` | When the required reboot was first seen. |
| `reboot_orchestrator_last_run_timestamp_seconds` | Last run. |
| `reboot_orchestrator_last_outcome{outcome,reason}` | The last run's outcome and reason. `announced` means the run is in its pre-reboot delay. |
| `reboot_orchestrator_consecutive_unsuccessful_runs` | Runs in a row that ended `blocked` or `failed` while a reboot was required. |
| `reboot_orchestrator_announced_timestamp_seconds` | Last time a reboot was announced. |
| `reboot_orchestrator_last_reboot_timestamp_seconds` | Last reboot started. |
| `reboot_orchestrator_health_check_success` | The last health check passed (0/1). |
| `reboot_orchestrator_last_health_check_success_timestamp_seconds` | Last passed health check. |

Alert rules on them are in [contrib](contrib.md#alert-rules).

**An invalid configuration does not show in
`reboot_orchestrator_consecutive_unsuccessful_runs`.** Without a valid
configuration the run does not know `TextfileDirectory=`, so it cannot write
its metrics, and the hourly `metrics` stops writing too. The
only sign is that `reboot-orchestrator-status.prom` goes stale, which
`RebootOrchestratorMetricsStale` catches. `reboot-orchestrator verify` names
the error.

## The fleet lock as a circuit breaker

The fleet lock is released only after a passed health check. A host whose
health check fails keeps its lock; with a lock group of N slots, N such hosts
stop the group's reboots until someone looks.
`reboot-orchestrator-health-check.service` keeps retrying, so once the cause
is fixed, the next attempt passes and releases the lock by itself. To release
it by hand, for example after deciding the host is fine:

```sh
sudo reboot-orchestrator release-lock
```

A later run on a host that still holds the lock ends `blocked` with "fleet
lock still held".

## Recovering a stuck host

### The host stayed up after a reboot call

If the reboot call returned an error while the host seemed to be shutting
down, the run keeps everything as for a reboot: the stop units stay stopped,
the drains stay in place and the fleet lock stays held. If the host then stays
up after all, nothing undoes that by itself. Every later run ends `blocked`
("restore pending: …", then "fleet lock still held"), and
`reboot_orchestrator_consecutive_unsuccessful_runs` climbs.

Either reboot by hand, which lets the restores and the health check finish as
after any reboot:

```sh
sudo systemctl reboot
```

or undo the attempt without a reboot:

```sh
sudo reboot-orchestrator restore
sudo systemctl start <the stop units>
sudo reboot-orchestrator release-lock
```

The stop units are the `Unit=` of the stop hooks
(`reboot-orchestrator cat <hook>`) and the units
`systemctl show -p Wants reboot-orchestrator-stop.target` lists.

### A restore that can never succeed

A drain record stays until its restore exits 0. If that can never happen (the
hook or the service it drained is gone for good), every run stays `blocked`
on "restore pending". Remove the record without running the restore:

```sh
sudo reboot-orchestrator forget-drain <hook>
sudo reboot-orchestrator forget-drain --all
```

What the drain took stays drained; undo it by hand if it still matters. Use
`forget-drain` only when the restore cannot work. When it merely failed (the
service was slow, the cluster was busy), fix the cause and run
`reboot-orchestrator restore` or let `reboot-orchestrator-restore.service`
retry.

### A lock that cannot be released through the server

`release-lock` releases the lock on the FleetLock server and then clears the
local record. When the server cannot be asked (it is gone, `[FleetLock] URL=`
was removed, the configuration is invalid), clear only the local record:

```sh
sudo reboot-orchestrator release-lock --forget
```

It warns that a server-side lock, if any, stays held; release that slot on
the server itself. Prefer plain `release-lock` whenever the server is
reachable.

`restore` refuses while a run is in progress. `release-lock` and
`forget-drain` also refuse while a run or a health check is in progress;
none of them waits.
