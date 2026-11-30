---
title: Metrics
description: The node_exporter textfiles reboot-orchestrator writes, and every metric in them.
category: reference
tags: [metrics, prometheus, node_exporter]
---

# Metrics

With [`[Metrics] TextfileDirectory=`](configuration.md#textfiledirectory) set to node_exporter's textfile collector
directory, reboot-orchestrator writes three files there, each atomically. Alerts on them are in
[Alert rules](alert-rules.md); what to watch, in [Monitor](../guides/monitor.md).

## Files

| File | Written by |
| --- | --- |
| `reboot-orchestrator-run.prom` | each `rebootctl run` |
| `reboot-orchestrator-health-check.prom` | each `rebootctl health-check` |
| `reboot-orchestrator-status.prom` | `reboot-orchestrator-metrics.timer`, hourly |

Without a valid configuration nothing knows `TextfileDirectory=`, so no file is written: an invalid configuration
shows only as `reboot-orchestrator-status.prom` going stale, which `RebootOrchestratorMetricsStale` catches.

## Metrics

| Metric | Type | Meaning |
| --- | --- | --- |
| `reboot_orchestrator_enabled` | gauge, 0/1 | `reboot-orchestrator.timer` is enabled and active. |
| `reboot_orchestrator_paused` | gauge, 0/1 | The host is paused. |
| `reboot_orchestrator_reboot_required` | gauge, 0/1 | The sentinel says a reboot is required. |
| `reboot_orchestrator_reboot_required_since_timestamp_seconds` | gauge | When the required reboot was first seen. |
| `reboot_orchestrator_last_run_timestamp_seconds` | gauge | When the last run started. |
| `reboot_orchestrator_last_outcome{outcome,reason}` | gauge, 1 | The last run's outcome and reason; `outcome="announced"` while a run is in its pre-reboot delay. |
| `reboot_orchestrator_consecutive_unsuccessful_runs` | gauge | Runs in a row that ended `blocked` or `failed`, unless the run had found no reboot required. The outcomes `rebooting`, `not_required` and `paused` reset it; `window_closed` leaves it unchanged. |
| `reboot_orchestrator_announced_timestamp_seconds` | gauge | When a reboot was last announced. |
| `reboot_orchestrator_last_reboot_timestamp_seconds` | gauge | When the last reboot started. |
| `reboot_orchestrator_health_check_success` | gauge, 0/1 | The last health check passed. |
| `reboot_orchestrator_last_health_check_success_timestamp_seconds` | gauge | When a health check last passed. |

The `reason` label is the run's reason ([Hook contract](hook-contract.md#reason)); it never holds credentials.

The journal has each run too: one entry with the fields `REBOOT_ORCHESTRATOR_OUTCOME` and
`REBOOT_ORCHESTRATOR_REASON`.
