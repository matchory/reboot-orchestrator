---
title: Move from kured or a homegrown script
description: Map what kured or a reboot script does onto reboot-orchestrator's windows, hooks and fleet lock.
category: guide
tags: [kured, migration, scripts]
---

# Move from kured or a homegrown script

reboot-orchestrator does for plain systemd hosts what kured does for Kubernetes nodes. This guide maps what you have
onto it. Why it is built the way it is: [Compared with other tools](../explanation/compared-with.md).

## From kured

| kured | reboot-orchestrator |
| --- | --- |
| `--reboot-sentinel` (`/var/run/reboot-required`) | [`[RebootSentinel] Path=`](../reference/configuration.md#path), the same file by default |
| `--reboot-sentinel-command` | [`[RebootSentinel] Command=`](../reference/configuration.md#command); exit 0 means required |
| `--start-time`, `--end-time`, `--reboot-days`, `--time-zone` | [`MaintenanceWindow=`](../reference/configuration.md#maintenancewindow) and `TimeZone=` |
| `--period` | `RetryIntervalSec=` |
| the lock on the DaemonSet, `--concurrency` | a [FleetLock](coordinate-a-fleet.md) server, with slots per group |
| `--drain-…` (cordon and drain the node) | a drain hook for each service on the host |
| `--blocking-pod-selector` | a precondition; for containers, [`reboot-orchestrator-docker`](../reference/packages/docker.md) |
| `--prometheus-url`, `--alert-filter-regexp` | [`reboot-orchestrator-prometheus`](../reference/packages/prometheus.md) |
| `--reboot-delay` | `PreRebootDelaySec=` |
| `--notify-url` | no equivalent; a precondition can notify, skipping it when `REBOOT_ORCHESTRATOR_DRY_RUN=1` |

What kured doesn't have: restores that undo each drain after the boot, a health check after the boot, and a lock
that a host which didn't come back healthy keeps, so the fleet stops.

On a Kubernetes node, keep kured: it knows about pods and the API server. reboot-orchestrator is for hosts with no
orchestrator above them, or one (Swarm, Nomad, Pacemaker) it drains through a hook.

## From a homegrown script

A reboot script usually checks a few things, stops some services, reboots, and maybe checks something after the boot.
Each part becomes a hook:

| The script | becomes |
| --- | --- |
| a cron or systemd timer at a fixed time | [`MaintenanceWindow=`](../reference/configuration.md#maintenancewindow) |
| "only if `/run/reboot-required` exists" | the default sentinel |
| "skip if a backup runs", "skip if someone is logged in" | preconditions: [Wait for a backup](../cookbook/wait-for-a-backup.md), [Nobody logged in](../cookbook/nobody-logged-in.md) |
| "take the node out of the load balancer / cluster" | a drain with a restore: [Write a hook](write-a-hook.md) |
| `systemctl stop db` before `reboot` | a stop hook: [Stop a database cleanly](../cookbook/stop-a-database.md) |
| "after boot, check the service answers" | a health hook: [Check a service after boot](../cookbook/check-a-service-after-boot.md) |
| a lock file on shared storage, "one host at a time" | a [fleet lock](coordinate-a-fleet.md) |

Move one host first. Disable the script's timer there, install the hooks, try each with `rebootctl test-hook`, and
let one window reboot it before you move the rest.

## Check it worked

```bash
sudo rebootctl run --dry-run --ignore-maintenance-window
```

lists every hook you added, in its phase, and says whether the host would reboot now.
