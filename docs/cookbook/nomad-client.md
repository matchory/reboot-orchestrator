---
title: Nomad client
description: Drain a Nomad client before its reboot, so its allocations move to other clients first.
category: guide
tags: [nomad, drain]
---

# Nomad client

A Nomad client going down loses its allocations until Nomad reschedules them. Draining it first moves them while it still runs.

```ini
[Hook]
Description=Drain this Nomad client
Phase=drain
ExecStart=/usr/local/libexec/nomad.sh drain
ExecRestore=/usr/local/libexec/nomad.sh restore
TimeoutSec=30min
EnvironmentFile=-/etc/reboot-orchestrator/contrib/nomad.env
```

The file: [`contrib/examples/nomad.hook`](../../contrib/examples/nomad.hook).

The script: [`contrib/examples/nomad.sh`](../../contrib/examples/nomad.sh).

Install the script and the hooks:

```bash
sudo install -m 0755 nomad.sh /usr/local/libexec/nomad.sh
sudo install -m 0644 nomad.hook /etc/reboot-orchestrator/hooks/
sudo rebootctl verify
```

Try them before a real reboot: [`rebootctl test-hook`](../guides/write-a-hook.md#try-it).

## Why it's safe

The drain blocks until the allocations have moved, or `NOMAD_DRAIN_DEADLINE` (25 minutes by default) stops the rest; keep the deadline below the hook's `TimeoutSec=` (30 minutes), or the hook is killed first. A client an operator made ineligible is left so: the drain records it and the restore doesn't touch it. After a reboot, the restore waits for the client to be ready, then ends the drain and makes it eligible again; it does the same twice without harm.

## Adjust

Set `NOMAD_ADDR` and `NOMAD_TOKEN` in `/etc/reboot-orchestrator/contrib/nomad.env`; the token needs `node:write`. Shorten the deadline for clients whose jobs restart quickly.
