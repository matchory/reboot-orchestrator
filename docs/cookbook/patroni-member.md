---
title: Patroni member
description: Reboot a PostgreSQL member managed by Patroni, moving the leader away first and waiting for replicas to keep up.
category: guide
tags: [patroni, postgresql, switchover]
---

# Patroni member

Rebooting the leader of a Patroni cluster forces a failover. A switchover first is planned and clean. Two hooks: a precondition that waits until every member runs and keeps up, and a drain that moves the leader off this host.

```ini
[Hook]
Description=Every Patroni member runs and keeps up
Phase=precondition
ExecStart=/usr/local/libexec/patroni.sh check
EnvironmentFile=-/etc/reboot-orchestrator/contrib/patroni.env
```

The file: [`contrib/examples/patroni-health.hook`](../../contrib/examples/patroni-health.hook).

```ini
[Hook]
Description=Move the Patroni leader off this host
Phase=drain
ExecStart=/usr/local/libexec/patroni.sh drain
ExecRestore=/usr/local/libexec/patroni.sh restore
TimeoutSec=10min
EnvironmentFile=-/etc/reboot-orchestrator/contrib/patroni.env
```

The file: [`contrib/examples/patroni.hook`](../../contrib/examples/patroni.hook).

The script: [`contrib/examples/patroni.sh`](../../contrib/examples/patroni.sh).

Install the script and the hooks:

```bash
sudo install -m 0755 patroni.sh /usr/local/libexec/patroni.sh
sudo install -m 0644 patroni-health.hook patroni.hook /etc/reboot-orchestrator/hooks/
sudo rebootctl verify
```

Try them before a real reboot: [`rebootctl test-hook`](../guides/write-a-hook.md#try-it).

## Why it's safe

The precondition defers while the cluster has no leader (a failover is under way) or a member isn't running or streaming, or lags more than `PATRONI_MAX_LAG` bytes, so a switchover never lands on a replica that is behind. The drain does nothing on a replica; on the leader it asks for a switchover and waits until another member leads. A refused switchover (no healthy candidate) defers. After a reboot the restore waits until this member runs and streams again; the leader stays where it moved.

## Adjust

Set `PATRONI_URL` if the REST API isn't on `127.0.0.1:8008`. The example has no authentication: if the API requires it, add it to the script's `curl` calls without putting the password on the command line. Needs `curl` and `jq`. Give the cluster's members one [lock group](one-host-per-cluster.md).
