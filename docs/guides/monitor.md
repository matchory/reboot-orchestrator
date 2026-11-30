---
title: Monitor
description: Collect reboot-orchestrator's metrics, load the alert rules, and watch pending security updates.
category: guide
tags: [monitoring, metrics, alerts, prometheus]
---

# Monitor

At the end, Prometheus (or any compatible system) knows for every host whether it needs a reboot, how its last run
ended and whether it came back healthy, and alerts you when a host is stuck. You need node_exporter with its textfile
collector on the hosts.

## Write the metrics

```ini
# /etc/reboot-orchestrator/reboot-orchestrator.conf.d/50-metrics.conf
[Metrics]
TextfileDirectory=/var/lib/prometheus/node-exporter
```

Use the directory your node_exporter reads (`--collector.textfile.directory`); Debian's and Ubuntu's
`prometheus-node-exporter` package reads `/var/lib/prometheus/node-exporter`. The next run, health check and hourly
`rebootctl metrics` write their files there. Every metric: [Metrics](../reference/metrics.md).

## Load the alert rules

Copy [`reboot-orchestrator.rules.yml`](../../contrib/prometheus/reboot-orchestrator.rules.yml) and load it like any
rules file:

```yaml
# prometheus.yml
rule_files:
  - /etc/prometheus/rules/reboot-orchestrator.rules.yml
```

or `vmalert -rule=…`. The thresholds are defaults: a reboot overdue after 7 days, 3 unsuccessful runs in a row, a host
not healthy an hour after its reboot, a pause older than 24 hours, metrics older than 2 hours. Change them in your copy
and run its tests again: `promtool test rules reboot-orchestrator.rules.test.yml`. When each fires:
[Alert rules](../reference/alert-rules.md).

`RebootOrchestratorMetricsStale` matters more than it looks: an invalid configuration stops every metrics file, so
the unsuccessful-runs counter can't rise. Stale metrics are the only sign; `rebootctl verify` names the error.

## Watch pending security updates

Debian's and Ubuntu's `prometheus-node-exporter-collectors` package exports `apt_upgrades_pending{origin}`; pending
security updates are

```text
apt_upgrades_pending{origin=~".*-security.*"}
```

Together with `reboot_orchestrator_reboot_required`, that shows hosts that got their updates but still run the old
kernel.

## Read a host's history

Each run logs one journal entry with its outcome and reason as fields:

```bash
journalctl -o verbose REBOOT_ORCHESTRATOR_OUTCOME=blocked
journalctl -u 'reboot-orchestrator-*' -b -1
```

The second shows the last boot's run and every hook's output, each under its own unit.

## Check it worked

In Prometheus, `reboot_orchestrator_enabled` has a series per host, and `reboot_orchestrator_last_run_timestamp_seconds`
moves after each window.
