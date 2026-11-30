---
title: Files and paths
description: The binary, units, targets, configuration, hook directories and state reboot-orchestrator installs and keeps.
category: reference
tags: [files, units, state]
---

# Files and paths

## Installed by the package

| Path | What |
| --- | --- |
| `/usr/bin/rebootctl` | The binary, every [command](commands.md). |
| `/usr/lib/systemd/system-generators/reboot-orchestrator-generator` | The same binary: writes the timer's schedule from the configuration. |
| `/etc/reboot-orchestrator/reboot-orchestrator.conf` | The [configuration](configuration.md), every key commented out at its default. A conffile. |
| `/usr/lib/reboot-orchestrator/hooks/` | Hooks from packages ([Hook files](hook-files.md#directories)). Empty in the core package. |
| `/etc/reboot-orchestrator/hooks/` | The administrator's hooks. |
| `/usr/libexec/reboot-orchestrator/<name>` | A contrib package's helper. |

## Units

In `/usr/lib/systemd/system/`. The package enables the restore, health-check and metrics units, never the timer:
installing changes nothing about when the host reboots.

| Unit | Does |
| --- | --- |
| `reboot-orchestrator.timer` | Starts the run at each maintenance window. Enabling it turns reboots on. |
| `reboot-orchestrator.service` | `rebootctl run`, oneshot. |
| `reboot-orchestrator-restore.service` | `rebootctl restore` after a boot, after `network-online.target`, not waiting for `multi-user.target`; restarts every 5 minutes on failure. |
| `reboot-orchestrator-health-check.service` | `rebootctl health-check` after `multi-user.target` and the restore service; restarts every 5 minutes on failure. Doesn't hold up the boot. |
| `reboot-orchestrator-metrics.timer`, `.service` | `rebootctl metrics`, hourly. |
| `reboot-orchestrator-precondition.target`, `-stop.target`, `-health.target` | Phases a unit joins by being wanted by them ([target members](hook-contract.md#target-members)). Never started. |

## State and runtime files

| Path | What |
| --- | --- |
| `/var/lib/reboot-orchestrator/` | State kept across reboots: last outcome, last reboot, boot ID, pause, the unsuccessful-runs counter, the fleet lock record. |
| `/var/lib/reboot-orchestrator/drained/` | One record per drain whose restore hasn't succeeded yet. |
| `/var/lib/reboot-orchestrator/hooks/<hook>/` | A hook's `$STATE_DIRECTORY`. |
| `/run/reboot-orchestrator/run.lock` | The run lock: held by a run exclusively, by a health check shared. |
| `/run/reboot-orchestrator/reason/` | The hooks' reason files. |
| `/run/reboot-orchestrator/hooks/` | Runtime hooks, gone after a reboot. |
| `/run/reboot-orchestrator/allow-logged-in-users` | Lets [logged-in-users](packages/logged-in-users.md) pass until the next reboot. |
