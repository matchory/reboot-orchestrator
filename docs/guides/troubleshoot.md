---
title: Troubleshoot
description: Find why a host didn't reboot, didn't come back healthy, or doesn't report metrics.
category: guide
tags: [troubleshooting, outcomes, debugging]
---

# Troubleshoot

Start with what the host says, then find your symptom below:

```bash
sudo rebootctl status
sudo rebootctl run --dry-run --ignore-maintenance-window
journalctl -u 'reboot-orchestrator*' -b
```

`status` shows the last outcome and its reason; the dry run says what a run would do now; the journal has the run and
every hook's output, each under its own unit.

## The host doesn't reboot

| Last outcome and reason | Cause | What to do |
| --- | --- | --- |
| none, `list-timers` shows no next start | The timer isn't enabled. | `sudo systemctl enable --now reboot-orchestrator.timer` |
| `not_required` | No sentinel path exists (`/run/reboot-required` by default). | Check `[RebootSentinel]`; `ls /run/reboot-required` |
| `paused` | Someone paused the host. | `status` shows why; `rebootctl unpause` |
| `failed`, `invalid config: …` | The configuration doesn't parse. | `rebootctl verify` names the error |
| `blocked`, `invalid hooks: …` | A hook file is invalid, or ordering has a cycle. | `rebootctl verify` |
| `blocked`, `<phase> <hook>: <reason>` or `exited <n>` | A precondition said no for this window. | Its journal: `journalctl -u 'reboot-orchestrator-precondition-*'` |
| `window_closed`, a hook's reason | A precondition kept deferring (75) until the cutoff. | Wait for the cause to clear, or widen the [window](choose-maintenance-windows.md#make-the-window-long-enough) |
| `window_closed`, `shutdown inhibited by …` | A process holds a shutdown inhibitor. | `systemd-inhibit --list` |
| `window_closed` or `blocked`, `fleet lock: …` | No free slot, or the server doesn't answer. | Which host holds the slot, on the server |
| `blocked`, `outside the maintenance window` | The run started outside every window, by hand or with a wrong `TimeZone=`. | `status`; `--ignore-maintenance-window` for a manual run |
| `blocked`, `restore pending: …` | A drain from an earlier attempt wasn't restored. | [A restore keeps failing](pause-and-recover.md#a-restore-keeps-failing) |
| `blocked`, `fleet lock still held` | The last reboot's health check didn't pass. | Below, then [release it](pause-and-recover.md#release-a-fleet-lock) |
| `failed`, `drain …` or `stop failed` | A drain or a stop failed; everything was undone. | The hook's journal |

## The host didn't come back healthy

```bash
journalctl -u reboot-orchestrator-health-check.service -b
journalctl -u reboot-orchestrator-restore.service -b
```

| The health check says | Cause | What to do |
| --- | --- | --- |
| `reboot did not happen: boot id unchanged since the reboot was started` | The reboot call returned without a reboot. | [The host stayed up](pause-and-recover.md#the-host-stayed-up-after-a-reboot-call) |
| `restore pending: …` | A restore failed or still runs. | The restore service's journal |
| `failed units: …` | A unit failed after the boot (`FailOnFailedUnits=yes`). | `systemctl --failed`; fix it, the check retries |
| `health <hook>: …` | A health hook failed. | `journalctl -u 'reboot-orchestrator-health-*'` |

The health check retries until `HealthCheckSec`, then the service restarts it every 5 minutes, so it passes by
itself once the cause is gone.

## Metrics are missing or stale

| Symptom | Cause |
| --- | --- |
| no `reboot-orchestrator-*.prom` file | `TextfileDirectory=` is empty, or names a directory that doesn't exist |
| the files stopped updating | The configuration became invalid: `rebootctl verify` |
| Prometheus has no series | node_exporter reads another directory: compare `--collector.textfile.directory` |
