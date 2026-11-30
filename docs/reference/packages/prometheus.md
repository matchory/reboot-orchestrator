---
title: reboot-orchestrator-prometheus
description: Defer the reboot while an alert about the host is firing in Prometheus.
category: reference
tags: [prometheus, alerts, precondition]
---

# reboot-orchestrator-prometheus

Defers the reboot while an alert about this host is firing. The helper runs
the instant query

```
ALERTS{alertstate="firing",<PROMETHEUS_ALERT_SELECTOR>,alertname!~"<PROMETHEUS_ALERT_IGNORE>"}
```

against any Prometheus-compatible query API. Any result: exit 75, the reason
naming the alerts. A query error, a status other than 200, or no answer within
30 seconds: exit 1, since firing alerts could not be ruled out.

The hook runs only once `/etc/reboot-orchestrator/contrib/prometheus-alerts.env`
exists; until then `run --dry-run` lists it as skipped.

| Variable | Default | Meaning |
|---|---|---|
| `PROMETHEUS_URL` | required | Base URL, `http` or `https`. `user:password@` in it is sent as basic auth. |
| `PROMETHEUS_ALERT_SELECTOR` | required | One or more label matchers that pick this host's alerts. `%H` is replaced by the host name. |
| `PROMETHEUS_ALERT_IGNORE` | `RebootOrchestrator.*` | Regular expression of alert names to ignore. |

```sh
# /etc/reboot-orchestrator/contrib/prometheus-alerts.env, mode 0600
PROMETHEUS_URL=https://reboots:secret@prometheus.example.com
PROMETHEUS_ALERT_SELECTOR=instance=~"%H(:[0-9]+)?"
```

The file can hold credentials; how to write it and the URL: [Packages](overview.md#settings).

`%H` is substituted as it is, the host name as the kernel reports it. In a
regular-expression matcher (`=~`) the dots in a name such as `web-1.example.com`
match any character, and an unanchored pattern such as `%H.*` also matches
`web-10`: anchor what follows `%H`, as above.

An empty selector is an error rather than "every alert", which would let any
alert in the fleet hold every host.

**Filter out the alerts the reboot itself causes.** The selector must not
match the alerts a reboot raises (the host down, its services restarting,
scrape failures), or every reboot leaves alerts that block the next host. The
default ignore list covers only this project's own alerts; that alone is not
enough. kured gives its users the same warning.
