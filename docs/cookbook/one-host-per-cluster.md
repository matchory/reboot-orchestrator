---
title: One host per cluster at a time
description: Make sure only one host of a cluster reboots at a time, with a fleet lock group per cluster.
category: guide
tags: [fleetlock, cluster, lock group]
---

# One host per cluster at a time

Random starts make it unlikely that two hosts of a cluster reboot at once; a fleet lock makes it impossible. Give each
cluster its own lock group, with one slot on the FleetLock server:

```ini
# /etc/reboot-orchestrator/reboot-orchestrator.conf.d/50-fleetlock.conf, on every host of the cluster
[FleetLock]
URL=https://fleetlock.example.com
Group=es-prod
```

## Why it's safe

A host takes the slot before its first drain and gives it back only after its health check passes, so the next host
waits until the first one is back and healthy. A host that doesn't come back healthy keeps the slot, and the cluster
stops rebooting until someone looks.

## Adjust

- One group per set of hosts that can't all be down at once; the number of slots is how many the set can lose.
- A cluster that needs time to recover after a host returns: add its health check as a precondition (the
  [Elasticsearch](elasticsearch.md), [Patroni](patroni-member.md) and [Ceph](ceph-osd-host.md) recipes do), so the
  next host's run waits for it.
- Setting up the server: [Coordinate a fleet](../guides/coordinate-a-fleet.md).
