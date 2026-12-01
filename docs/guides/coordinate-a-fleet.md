---
title: Coordinate a fleet
description: Let only as many hosts of a group reboot at once as the group can lose, with a FleetLock server.
category: guide
tags: [fleetlock, lock, cluster, fleet]
---

# Coordinate a fleet

At the end, hosts that serve the same thing take turns: a host reboots only while it holds one of its group's slots
on a FleetLock server, and keeps the slot until it is healthy again. How the lock works and why a failed host keeps
it: [The fleet lock](../explanation/fleet-lock.md).

You need a server that speaks the [FleetLock protocol](https://coreos.github.io/zincati/development/fleetlock/protocol/),
the protocol Fedora CoreOS's Zincati uses. Two that exist: [airlock](https://github.com/coreos/airlock), backed by
etcd, and [fleetlock](https://github.com/poseidon/fleetlock), backed by Kubernetes. Both set the number of slots per
group.

## Configure the hosts

```ini
# /etc/reboot-orchestrator/reboot-orchestrator.conf.d/50-fleetlock.conf
[FleetLock]
URL=https://fleetlock.example.com
Group=es-prod
```

One group per set of hosts that may not all be down at once: an Elasticsearch cluster, a database's replicas, the
workers behind one load balancer. Give the group as many slots on the server as the set can lose at once, usually one.
Hosts in no shared set can stay in `default` or go without a lock.

```bash
sudo rebootctl verify
```

## What happens in a run

1. After the preconditions pass and inside the window, the run asks for a slot. No free slot is a temporary failure:
   it retries every `RetryIntervalSec` until the cutoff.
2. With the slot, it drains, stops and reboots.
3. After the boot, the health check passes, waits `LockReleaseDelaySec`, and releases the slot.

If anything fails before the reboot, the run restores its drains and releases the slot only when the host is back as
it found it. If the health check fails, the slot stays taken: with one slot, the group stops rebooting until someone
looks. That is deliberate ([circuit breaker](../explanation/fleet-lock.md#the-circuit-breaker)); release it with
[`rebootctl release-lock`](pause-and-recover.md#release-a-fleet-lock) once the host is fine.

## Give a cluster time to recover

A host is back and healthy before its cluster is: Elasticsearch still recovers shards, a database replica still
catches up. Two ways to keep the next host from going early:

- a precondition that waits for the cluster (the [Elasticsearch](../cookbook/elasticsearch.md) and
  [Patroni](../cookbook/patroni-member.md) recipes do), so the next host's run defers until it's healthy;
- `LockReleaseDelaySec`, when a fixed wait is enough.

## Check it worked

```bash
sudo rebootctl status
```

shows whether the host holds the lock. During a reboot the server lists the host's slot; afterwards it's free.
