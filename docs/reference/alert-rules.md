---
title: Alert rules
description: The Prometheus alert rules shipped with reboot-orchestrator, and when each fires.
category: reference
tags: [alerts, prometheus, rules]
---

# Alert rules

[`contrib/prometheus/reboot-orchestrator.rules.yml`](../../contrib/prometheus/reboot-orchestrator.rules.yml) holds
alerts on the [metrics](metrics.md). The thresholds are defaults to copy and change. Tests for every rule are beside
it, for `promtool test rules reboot-orchestrator.rules.test.yml`.

| Alert | Severity | Fires when |
| --- | --- | --- |
| `RebootOrchestratorRebootOverdue` | warning | A reboot has been required for more than 7 days. |
| `RebootOrchestratorUnsuccessfulRuns` | warning | `reboot_orchestrator_consecutive_unsuccessful_runs` is 3 or more. |
| `RebootOrchestratorHostDidNotReturnHealthy` | critical | For 10 minutes: a reboot started more than an hour ago and no health check has passed since, or the last health check failed. |
| `RebootOrchestratorPaused` | warning | The host has been paused for 24 hours. |
| `RebootOrchestratorMetricsStale` | warning | `reboot-orchestrator-status.prom` is older than 2 hours, usually an invalid configuration. |

`RebootOrchestratorMetricsStale` reads `node_textfile_mtime_seconds`, which node_exporter's textfile collector
exports. Loading the file: [Monitor](../guides/monitor.md#load-the-alert-rules).
