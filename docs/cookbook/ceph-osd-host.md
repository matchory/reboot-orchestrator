---
title: Ceph OSD host
description: Reboot a Ceph OSD host without the cluster rebalancing, and only while the cluster is healthy.
category: guide
tags: [ceph, osd, noout]
---

# Ceph OSD host

When OSDs go down, Ceph starts copying their data elsewhere after a while; for a reboot that is wasted work. Two hooks: a precondition that waits for `HEALTH_OK`, and a drain that sets `noout`.

```ini
[Hook]
Description=The Ceph cluster is HEALTH_OK
Phase=precondition
ExecStart=/usr/local/libexec/ceph.sh check
EnvironmentFile=-/etc/reboot-orchestrator/contrib/ceph.env
```

The file: [`contrib/examples/ceph-health.hook`](../../contrib/examples/ceph-health.hook).

```ini
[Hook]
Description=Keep Ceph from rebalancing while this host is down
Phase=drain
ExecStart=/usr/local/libexec/ceph.sh drain
ExecRestore=/usr/local/libexec/ceph.sh restore
EnvironmentFile=-/etc/reboot-orchestrator/contrib/ceph.env
```

The file: [`contrib/examples/ceph.hook`](../../contrib/examples/ceph.hook).

The script: [`contrib/examples/ceph.sh`](../../contrib/examples/ceph.sh).

Install the script and the hooks:

```bash
sudo install -m 0755 ceph.sh /usr/local/libexec/ceph.sh
sudo install -m 0644 ceph-health.hook ceph.hook /etc/reboot-orchestrator/hooks/
sudo rebootctl verify
```

Try them before a real reboot: [`rebootctl test-hook`](../guides/write-a-hook.md#try-it).

## Why it's safe

`noout` is a cluster-wide flag, so give the cluster's hosts one [lock group](one-host-per-cluster.md) with one slot: two hosts down at once would be the outage the flag hides. A flag an operator set is left set. After a reboot the restore unsets it and waits for `HEALTH_OK` before the host counts as healthy, so the next host waits for the cluster to recover.

## Adjust

The hooks run `ceph` on the host; on a cephadm host without the host CLI, install `ceph-common` or call `cephadm shell -- ceph` in the script. Without it the hooks fail and hold the reboot. The `ceph` command needs a key that may set flags: set `CEPH_ARGS` (for example `--id reboot`) in `/etc/reboot-orchestrator/contrib/ceph.env`. `WAIT_TIMEOUT` bounds each of the restore's two waits, for `ceph health` to answer and then for `HEALTH_OK`; keep it below half the drain timeout.
