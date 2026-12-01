---
title: FAQ
description: Short answers to the questions people ask first, with a link to where each is explained in full.
category: guide
tags: [faq, questions]
---

# FAQ

## Why didn't my host reboot?

`sudo rebootctl status` shows the last run's outcome and reason; `sudo rebootctl run --dry-run
--ignore-maintenance-window` says what a run would do now. The usual causes, from most to least common: the timer
isn't enabled, no reboot is required, a precondition said no, the window closed while a check kept deferring.
Every outcome and its fix: [Troubleshoot](../guides/troubleshoot.md).

## How do I reboot now?

`sudo rebootctl run --ignore-maintenance-window` runs every check except the window, once. `systemctl reboot` reboots
whatever the checks say; restores and the health check still run after the boot.
[Pause and recover](../guides/pause-and-recover.md#reboot-now).

## Does installing it reboot my hosts?

No. Installing enables the restore, health-check and metrics units, never the timer. A host reboots itself only once
you run `systemctl enable --now reboot-orchestrator.timer`.

## How does it know a reboot is needed?

From `/run/reboot-required`, which Debian and Ubuntu create when an update needs one. Other paths, or a command such
as `needrestart` or `dnf needs-restarting -r` behind a wrapper:
[`[RebootSentinel]`](../reference/configuration.md#rebootsentinel).

## What if the host doesn't come back?

It keeps its fleet lock, so the rest of its group stops rebooting, and `RebootOrchestratorHostDidNotReturnHealthy`
fires an hour after the reboot. Once it's back and healthy the lock is released by itself.
[The fleet lock](../explanation/fleet-lock.md#the-circuit-breaker).

## Do I need a fleet lock?

Not for a single host, or for hosts nothing depends on together. As soon as two hosts serve the same thing, yes:
random start times make a collision unlikely, a lock makes it impossible.
[Coordinate a fleet](../guides/coordinate-a-fleet.md).

## Does it run on RHEL, Fedora or Rocky?

Packages are built for Debian and Ubuntu. Nothing in the tool depends on apt or dpkg except the `dpkg` package, and
`[RebootSentinel] Command=` takes `dnf needs-restarting -r` behind a wrapper; there are no RPM packages yet.

## Does it work in containers, or on Kubernetes nodes?

It reboots hosts that run systemd as their init. On a Kubernetes node use [kured](https://kured.dev), which knows
about pods. On a Docker or Swarm host, it gates on containers with the [docker](../reference/packages/docker.md)
package and drains a Swarm node with the [Swarm recipe](swarm-worker.md).

## How is it different from kured or unattended-upgrades?

kured does this for Kubernetes nodes; unattended-upgrades installs updates and can reboot at a fixed time without
asking any service. reboot-orchestrator runs checks, drains with restores and a health check on plain systemd hosts.
[Compared with other tools](../explanation/compared-with.md).

## Which language do I write a hook in?

Any. A hook is a program that exits 0, 75 or something else, and may write one line of reason to a file. The
[skeletons](../guides/write-a-hook.md#a-drain-and-its-restore) are complete examples in sh and Python.

## Can a hook run without root?

Yes, with `User=` and `Group=` in the hook file. Do that for every hook that doesn't need root.
[Security model](../explanation/security-model.md).
