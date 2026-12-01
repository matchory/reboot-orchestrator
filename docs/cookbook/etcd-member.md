---
title: etcd member
description: Reboot an etcd member only while the cluster keeps quorum without it.
category: guide
tags: [etcd, quorum, precondition]
---

# etcd member

An etcd cluster needs a majority of its voting members. This precondition lets a member reboot only when every member is healthy and there are enough of them.

```ini
[Hook]
Description=The etcd cluster keeps quorum without this member
Phase=precondition
ExecStart=/usr/local/libexec/etcd.sh check
EnvironmentFile=-/etc/reboot-orchestrator/contrib/etcd.env
```

The file: [`contrib/examples/etcd.hook`](../../contrib/examples/etcd.hook).

The script: [`contrib/examples/etcd.sh`](../../contrib/examples/etcd.sh).

Install the script and the hooks:

```bash
sudo install -m 0755 etcd.sh /usr/local/libexec/etcd.sh
sudo install -m 0644 etcd.hook /etc/reboot-orchestrator/hooks/
sudo rebootctl verify
```

Try them before a real reboot: [`rebootctl test-hook`](../guides/write-a-hook.md#try-it).

## Why it's safe

With fewer than three voting members, one member down is already too many: the precondition blocks (exit 1), because waiting won't fix it. An unhealthy member defers (75): the run waits until it recovers. Learners don't count towards quorum.

## Adjust

The hook runs `etcdctl` from systemd's default `PATH`, which includes `/usr/local/bin`; without it the hook fails and holds the reboot, as does a health answer missing a member. Set `ETCDCTL_ENDPOINTS` and the certificate variables in `/etc/reboot-orchestrator/contrib/etcd.env`. Needs `jq`. Give the members one [lock group](one-host-per-cluster.md), so two members never reboot at once.
