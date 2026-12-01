---
title: Hook contract
description: What a hook's command must do, what it gets, and what the runner does with its result.
category: reference
tags: [hooks, contract, exit codes, environment]
---

# Hook contract

The contract between a hook and the runner: exit codes, the reason, the variables and environment a command gets,
drains and their restore, stops, and target members. It is public API from 1.0. The file format is in
[Hook files](hook-files.md); a walk-through, in [Write a hook](../guides/write-a-hook.md).

## Exit codes

Exit **0** is success, **75** (`EX_TEMPFAIL`) a temporary failure, anything else, or running into the timeout, a
failure.

| Phase | 0 | 75 | other or timeout |
| --- | --- | --- | --- |
| precondition | pass | try again after `RetryIntervalSec` | `blocked` for this window |
| drain | drained | restore it, try again later | restore it, run `failed` |
| restore | restored | failure, retried until `HealthCheckSec` | failure, retried |
| health | healthy | failure, retried until `HealthCheckSec` | failure, retried |

Temporary failures are retried until the window's cutoff; then the run ends `window_closed`.

## Reason

Write one line to `$REBOOT_ORCHESTRATOR_REASON_FILE` to say why a hook didn't pass. It becomes the run's reason, as
in `drain elasticsearch.hook: cluster yellow`, in the journal, in `rebootctl status` and in the
`reboot_orchestrator_last_outcome` metric's `reason` label. Without it the reason is `<phase> <hook> exited <code>`,
or that it was killed after its timeout. Keep secrets out of it.

## Variables

| Variable | Value |
| --- | --- |
| `REBOOT_ORCHESTRATOR_PHASE` | The phase. |
| `REBOOT_ORCHESTRATOR_ACTION` | `start`, or `restore` for `ExecRestore=`. |
| `REBOOT_ORCHESTRATOR_REASON_FILE` | Where to write a reason. |
| `REBOOT_ORCHESTRATOR_DRY_RUN` | `1` in `run --dry-run`, unset otherwise. |
| `REBOOT_ORCHESTRATOR_RESTORE` | For a restore only: `aborted` or `after-boot` ([below](#drains-and-restores)). |
| `STATE_DIRECTORY` | A directory of the hook's own under `/var/lib/reboot-orchestrator/hooks/`, kept across reboots. |

## The environment a command gets

Each command runs as a transient system service, `reboot-orchestrator-<phase>-<action>-<hook>.service` (the hook's
name without `.hook`, escaped as `systemd-escape` does), not as a child of `rebootctl`. Its output is in the journal
under that unit (`journalctl -u 'reboot-orchestrator-drain-*'`). The unit is killed, cgroup and all, when its timeout
runs out, and removed once it exits, so it leaves no failed unit behind. It gets:

- working directory `/`, stdin `/dev/null`, stdout and stderr to the journal;
- systemd's default `PATH` for services (`/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin`);
- `HOME`, `USER`, `LOGNAME` and `SHELL` only with `User=`;
- the variables above, plus those from `EnvironmentFile=`; nothing from the shell that started the run.

A restore after a reboot runs from `reboot-orchestrator-restore.service`, which starts after `network-online.target`
but doesn't wait for `multi-user.target`: the service the restore puts back may not be running yet.

## Preconditions

A precondition must not change anything: `run --dry-run` runs it, with `REBOOT_ORCHESTRATOR_DRY_RUN=1` set so it can
skip side effects such as notifications. [`rebootctl defer-while-active`](commands.md#defer-while-active) is a
ready-made precondition that exits 75 while a matching unit is active or activating.

## Drains and restores

Once a drain starts, it is recorded in `/var/lib/reboot-orchestrator/drained/`, with the boot it ran in, and its
restore will run:

- after an aborted attempt, right away, for every drain that started (the failing one included), most recent first;
- after the reboot, early in boot, from `reboot-orchestrator-restore.service`, in reverse drain order.

The record goes once the restore exits 0; a failing restore is retried, and the health check fails while one is
pending. `REBOOT_ORCHESTRATOR_RESTORE` is `aborted` when the host hasn't rebooted since the drain and `after-boot`
when it has. It goes by the boot ID: a `rebootctl restore` run by hand in the same boot is `aborted`, a host that
crashed in the middle of a drain is `after-boot`, and a record from before the boot ID was kept counts as
`after-boot`. `aborted` does not mean the services are up: if the stop batch ran before the attempt was aborted,
its units were started again just before the restores run, and may still be coming up.

A restore must:

- be idempotent, and safe after a drain that did nothing or failed halfway;
- wait for its own service to be up, since it may run before that service has started;
- leave the host as the drain found it: a drain that finds its service already drained (an operator drained the
  node by hand) records that in `$STATE_DIRECTORY`, and its restore leaves it drained.

## Stops

All stop units, from stop hooks and from the stop target, are stopped together in one systemd transaction, so
systemd orders them by the units' own `After=`, as at shutdown. An order that matters must therefore be in the units
already; shutdown needs it too. A unit killed after its `TimeoutStopSec=` counts as stopped. If the stop fails, every
unit it stopped is started again, every drain is restored, and the run is `failed`.

## Health

Health hooks run after the boot, once no drain record is left. They are retried until `HealthCheckSec`; if they
never pass, the health check fails and the host keeps its fleet lock.

## Target members

An ordinary service joins a phase by being wanted by its target:

| Target | What the runner does | The unit must be |
| --- | --- | --- |
| `reboot-orchestrator-precondition.target` | Starts it and reads its exit status, as for a precondition hook | `Type=oneshot` without `RemainAfterExit=yes` |
| `reboot-orchestrator-stop.target` | Stops it with the stop batch | any type |
| `reboot-orchestrator-health.target` | Starts it after the boot; success is `Result=success` | `Type=oneshot` without `RemainAfterExit=yes` |

Add the unit with `[Install] WantedBy=reboot-orchestrator-health.target` and `systemctl enable`, or with a `Wants=`
drop-in on the target. The targets themselves are never started; the runner only reads what they want. A
precondition or health member that isn't `Type=oneshot`, or has `RemainAfterExit=yes`, makes the run `blocked`.

A member's own `Description=` is shown where a hook's would be, the phase's timeout ceiling applies (the runner stops a
unit that overruns), and it gives a reason by writing `/run/reboot-orchestrator/reason/<unit>`. Precondition and
health members that fail are reset once read, so they don't trip the failed-units check.
