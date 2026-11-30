---
title: Compared with other tools
description: How reboot-orchestrator relates to kured, Zincati, Windows Cluster-Aware Updating, unattended-upgrades and others.
category: explanation
tags: [kured, zincati, cau, unattended-upgrades, comparison]
---

# Compared with other tools

Safe reboots after updates are a solved problem on some platforms: kured for Kubernetes nodes, Zincati for Fedora
CoreOS and Flatcar, Cluster-Aware Updating for Windows failover clusters. On plain systemd hosts, VMs and bare metal
running stateful services, the usual choices are unattended-upgrades' `Automatic-Reboot`, which asks no service
first, or a script. reboot-orchestrator does the whole cycle there: checks, drains with restores, ordered stops, the
reboot, restores, and a health check, inside a window, failing closed.

## kured

kured reboots Kubernetes nodes one at a time: it takes a lock on its DaemonSet, cordons and drains the node, reboots,
and uncordons it. reboot-orchestrator takes its shape and several details from it: one restore for an aborted attempt
and after the reboot (kured uncordons in both), leaving alone a node that was cordoned before, the sentinel command,
the delay before releasing the lock, and the Prometheus-alert precondition with kured's warning to filter out the
alerts the reboot itself causes.

What differs: there is no Kubernetes to ask, so drains are hooks you write per service, and the lock is an external
FleetLock server. And reboot-orchestrator checks the host after the boot, holding the lock until it is healthy.

On a Kubernetes node, use kured.

## Zincati and FleetLock

Zincati updates and reboots image-based Fedora CoreOS and Flatcar hosts. reboot-orchestrator speaks its lock
protocol, FleetLock, so its servers (airlock, poseidon's fleetlock) work unchanged, derives its node id the same way,
and writes maintenance windows the way Zincati does: days, a start and a length, across midnight, with the same
daylight-saving caveats. Zincati releases the lock at boot; reboot-orchestrator only after the health check.

## Windows Cluster-Aware Updating

CAU runs pre- and post-update scripts around each node of a failover cluster and stops when too many nodes fail
(`MaxFailedNodes`). reboot-orchestrator's preconditions and health hooks are those scripts, a reboot that doesn't
happen counts as a failure, and a host whose health check fails keeps its fleet lock: the same circuit breaker. Its
`ForceRecovery` is `rebootctl release-lock`.

## unattended-upgrades and dnf-automatic

They install updates; `Automatic-Reboot` then reboots at a set time, whatever runs on the host. reboot-orchestrator
doesn't install anything: keep unattended-upgrades for the updates and let it do the reboots
([Replace unattended-upgrades' reboot](../guides/replace-unattended-upgrades-reboot.md)).

## needrestart and dnf needs-restarting

They tell you whether a reboot is needed. Either can be the sentinel command (`[RebootSentinel] Command=`), wrapped
where needed: `dnf needs-restarting -r` exits 1 both for "reboot needed" and for errors, and a sentinel command must
fail closed.

## Others

AWS Systems Manager's maintenance windows stop starting new work when too little of the window is left: that is
`CutoffSec`. Ansible's `reboot` module proves the reboot by comparing the boot ID: so does the health check. The
archived alphagov/puppet-unattended_reboot had the shape (check scripts and an etcd lock) but no restore and no
check after the boot.

## Not done

reboot-orchestrator doesn't install updates, doesn't run on Kubernetes nodes or image-based systems, doesn't support
init systems other than systemd, and has no daemon, UI, notifications or lock server of its own. It doesn't use
soft-reboot or kexec: soft-reboot keeps the running kernel, and kexec skips the firmware, so new microcode may not
load; a new kernel or microcode is the most common reason for a required reboot.
