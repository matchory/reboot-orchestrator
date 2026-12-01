---
title: Pacemaker node
description: Put a Pacemaker node into standby before its reboot, so its resources move first.
category: guide
tags: [pacemaker, pcs, standby]
---

# Pacemaker node

A Pacemaker node that reboots fails its resources over the hard way. Standby moves them first, cleanly.

```ini
[Hook]
Description=Put this Pacemaker node into standby
Phase=drain
ExecStart=/usr/local/libexec/pacemaker.sh drain
ExecRestore=/usr/local/libexec/pacemaker.sh restore
TimeoutSec=20min
EnvironmentFile=-/etc/reboot-orchestrator/contrib/pacemaker.env
```

The file: [`contrib/examples/pacemaker.hook`](../../contrib/examples/pacemaker.hook).

The script: [`contrib/examples/pacemaker.sh`](../../contrib/examples/pacemaker.sh).

Install the script and the hooks:

```bash
sudo install -m 0755 pacemaker.sh /usr/local/libexec/pacemaker.sh
sudo install -m 0644 pacemaker.hook /etc/reboot-orchestrator/hooks/
sudo rebootctl verify
```

Try them before a real reboot: [`rebootctl test-hook`](../guides/write-a-hook.md#try-it).

## Why it's safe

`pcs node standby --wait` returns once the resources have moved, or fails after `PCS_WAIT` seconds. A node an operator put into standby stays there. After a reboot the restore waits for the cluster stack to answer, then takes the node out of standby. The two waits add up, `WAIT_TIMEOUT` and `PCS_WAIT`: keep their sum below the hook's `TimeoutSec=` (20 minutes), or the restore is killed first.

## Adjust

Give the cluster's nodes one [lock group](one-host-per-cluster.md): two nodes in standby at once may leave no place for the resources.
