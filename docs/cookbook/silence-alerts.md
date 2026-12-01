---
title: Silence alerts
description: Keep a host's reboot from paging anyone, with a silence in Alertmanager.
category: guide
tags: [alertmanager, alerts, silence]
---

# Silence alerts

A reboot takes a host down, and the alerts that follow page someone for nothing. Install the package that silences the
host's alerts in Alertmanager while it reboots:

```bash
sudo apt install reboot-orchestrator-alertmanager-silence
```

```bash
# /etc/reboot-orchestrator/contrib/alertmanager-silence.env, mode 0600
ALERTMANAGER_URL=https://alertmanager.example.com
ALERTMANAGER_MATCHERS=instance=~"%H(:[0-9]+)?"
```

Its drain creates the silence; after the reboot its restore lets it run out a grace period while the services start,
and after an aborted attempt it expires it at once. Every setting:
[alertmanager-silence](../reference/packages/alertmanager-silence.md).

## When to use it

When the host's alerts go to Alertmanager. The silence ends by itself after `ALERTMANAGER_SILENCE_DURATION` (2 hours
by default), so a host that never comes back pages after all.

Pair it with [`reboot-orchestrator-prometheus`](../reference/packages/prometheus.md), which holds the reboot while an
alert about the host fires: a host with a real problem shouldn't reboot it away.
