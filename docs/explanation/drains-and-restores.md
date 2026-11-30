---
title: Drains and restores
description: Why every drain has a restore, when restores run, and what a restore has to cope with.
category: explanation
tags: [drain, restore, records]
---

# Drains and restores

A drain moves work off the host before the reboot: it takes the node out of a cluster, a load balancer or a
scheduler. Whatever a drain does must be undone, whether the host rebooted or the attempt was called off. So every
drain hook names its undo, `ExecRestore=`, and the runner makes sure it runs.

## One restore for both cases

A restore runs in two situations:

- **after an aborted attempt**: a later drain failed, a stop failed, logind refused the reboot. The run restores every
  drain that started, the failing one included, most recent first, before it ends;
- **after the reboot**: `reboot-orchestrator-restore.service` restores every recorded drain early in boot, in
  reverse drain order.

It is one command for both, as kured uses one uncordon for both, because a second command would be a second thing
to get right. `REBOOT_ORCHESTRATOR_RESTORE` (`aborted` or `after-boot`) lets a restore tell them apart when that
matters: an Alertmanager silence is expired at once after an aborted attempt, but kept for a grace period after a
reboot, while the services start.

## Records

Before a drain starts, the runner writes a record to `/var/lib/reboot-orchestrator/drained/`: which hook, its
restore command as it was then, and the boot it ran in. The record goes only once the restore exits 0. So:

- a host that crashes mid-drain still restores after it comes back;
- a hook file that changed or vanished still gets the restore it was drained with;
- a restore that fails keeps its record and is retried; the health check fails while one is pending, and the fleet
  lock stays held.

A restore that can never succeed blocks the host until someone removes its record with `rebootctl forget-drain`.

## What a restore has to cope with

Because it runs in both situations, at any point, possibly twice:

- **It runs after any drain**, including one that did nothing or stopped halfway, so it must be idempotent.
- **It runs early in boot**, before `multi-user.target`, so the service it restores may not be up yet: it waits.
- **It must not undo an operator's drain.** If the node was drained by hand before the run, the drain records that in
  its `$STATE_DIRECTORY` and the restore leaves the node drained, as kured leaves a node cordoned that was cordoned
  before.

The [skeletons](../../contrib/examples/skeleton.sh) do all three; [Write a hook](../guides/write-a-hook.md) walks
through them.

## Stops are not drains

A stop shuts a service down: a database that wants a clean shutdown, a service whose order matters. Stops have no
restore: if the reboot is called off, the runner starts the stopped units again, and after a reboot systemd starts
them as at any boot. All stop units go down in one systemd transaction, ordered by their own `After=`, as at
shutdown.
