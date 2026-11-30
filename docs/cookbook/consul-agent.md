---
title: Consul agent
description: Take a host out of Consul's catalog before its reboot, so nothing is routed to it.
category: guide
tags: [consul, maintenance mode, drain]
---

# Consul agent

Services on a rebooting host stay in Consul's catalog until their checks fail. Maintenance mode takes them out first.

```ini
[Hook]
Description=Put this Consul agent into maintenance mode
Phase=drain
ExecStart=/usr/local/libexec/consul.sh drain
ExecRestore=/usr/local/libexec/consul.sh restore
ConditionPathExists=/usr/bin/consul
EnvironmentFile=-/etc/reboot-orchestrator/contrib/consul.env
```

The file: [`contrib/examples/consul.hook`](../../contrib/examples/consul.hook).

The script: [`contrib/examples/consul.sh`](../../contrib/examples/consul.sh).

Install the script and the hooks:

```bash
sudo install -m 0755 consul.sh /usr/local/libexec/consul.sh
sudo install -m 0644 consul.hook /etc/reboot-orchestrator/hooks/
sudo rebootctl verify
```

Try them before a real reboot: [`rebootctl test-hook`](../guides/write-a-hook.md#try-it).

## Why it's safe

`consul maint -enable` marks the node in maintenance, so its services stop being returned as healthy. A node an operator put into maintenance stays there: the drain records it, the restore leaves it. After a reboot the restore waits for the agent to answer, then disables maintenance mode.

## Adjust

Set `CONSUL_HTTP_ADDR` and `CONSUL_HTTP_TOKEN` in `/etc/reboot-orchestrator/contrib/consul.env`; the token needs write access to the node. Order other drains after this one (`After=consul.hook`) when they depend on traffic having moved.
