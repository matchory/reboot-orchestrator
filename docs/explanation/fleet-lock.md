---
title: The fleet lock
description: How hosts take turns through a FleetLock server, and why a host that doesn't come back keeps its slot.
category: explanation
tags: [fleetlock, lock, circuit breaker]
---

# The fleet lock

Random starts within a window make it unlikely that two hosts of a cluster reboot at once. A fleet lock makes it
impossible: a host reboots only while it holds one of its group's slots on a FleetLock server.

## The protocol

reboot-orchestrator speaks [FleetLock](https://coreos.github.io/zincati/development/fleetlock/protocol/), the protocol
Fedora CoreOS's Zincati uses, so existing servers work: `POST /v1/pre-reboot` to take a slot, `POST
/v1/steady-state` to give it back, each with the host's id and group. The id is derived from `/etc/machine-id` the way
Zincati derives its own, an application-specific id, so the machine id itself never leaves the host. The server keeps
the slots; there is no server of reboot-orchestrator's own.

Any answer but HTTP 200 is a temporary failure, retried until the cutoff: the protocol can't tell a busy lock from a
broken server (airlock answers 500 for both), and guessing wrong would reboot a host that should have waited.

## When the slot is taken and given back

A run takes the slot after its preconditions and the window gate pass, before the first drain. It gives it back in
two cases:

- **the attempt was called off** and the host is back as the run found it: every restore succeeded and every stopped
  unit runs again;
- **the reboot happened** and the health check passed, after `LockReleaseDelaySec`.

Zincati releases its lock as soon as the host has booted. reboot-orchestrator waits for the health check, because a
host that booted isn't necessarily a host that works.

## The circuit breaker

A host whose health check fails keeps its slot. With one slot per group, the group stops rebooting: the next host's
run waits for a slot that never frees, until someone looks. With N slots, N hosts that didn't come back healthy stop
the group. This is Windows Cluster-Aware Updating's `MaxFailedNodes` idea: a fault that every reboot causes stops at
the first host instead of spreading to all of them.

The health check keeps retrying, so a transient fault clears itself and the slot is released. A host that is fine
after all is released by hand with `rebootctl release-lock` ([Pause and recover](../guides/pause-and-recover.md)).

## Groups

A group is a set of hosts that may not all be down at once. Hosts of different clusters belong in different groups,
or one cluster's maintenance holds up the other's. The number of slots is the number of hosts the set can lose at
once; for most clusters that is one.
