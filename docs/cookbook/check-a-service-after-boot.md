---
title: Check a service after boot
description: Make the health check after a reboot wait until your service answers.
category: guide
tags: [health, http, after boot]
---

# Check a service after boot

The health check after a boot fails on failed units, but a service can run and still not work. A health hook asks
the service itself:

```ini
[Hook]
Description=The web service answers
Phase=health
ExecStart=/usr/bin/curl -fsS --max-time 5 -o /dev/null http://127.0.0.1:8080/healthz
User=nobody
```

The file: [`contrib/examples/service-health.hook`](../../contrib/examples/service-health.hook).

## Why it's safe

Health hooks run after the boot, once every drain is restored, and are retried until `HealthCheckSec`. Until one
passes, the host keeps its fleet lock, so the next host of its group doesn't reboot into a fleet with a broken
member. `User=nobody` keeps the check from running as root, which it doesn't need.

## Adjust

- Use your service's own health endpoint and port. `curl -f` fails on HTTP 400 and above.
- A check that takes a while to pass (a cache warming up) is fine: it is retried until `HealthCheckSec`
  (default 10 minutes).
- A service with a `Type=oneshot` check unit of its own can join the health phase instead:
  [target members](../reference/hook-contract.md#target-members).
