---
title: reboot-orchestrator-storage
description: Hold the reboot while software RAID or ZFS rebuilds, and block it when redundancy is lost.
category: reference
tags: [raid, mdadm, zfs, precondition]
---

# reboot-orchestrator-storage

Holds the reboot while software RAID or ZFS rebuilds, and blocks it when
redundancy is lost and nothing is rebuilding it, so a human looks first.

- md, for every array in `/sys/block/md*/md/`: exit 75 while `sync_action`
  is `resync`, `recover` or `reshape`. Exit 1 if the array is degraded and
  not recovering. A `check` or `repair` (the monthly scrub) passes: it
  resumes after the reboot. Arrays without redundancy (raid0, linear) pass.
- ZFS, when `zpool` is installed and the module loaded (`/dev/zfs`): exit 75
  while a pool resilvers (dRAID's rebuild included), 1 for a pool that is
  not `ONLINE` and not resilvering, or when `zpool status` does not answer
  within 60 seconds. A scrub passes: it resumes after the reboot.
- A host with neither passes.

Anything degraded with nothing rebuilding it wins over a rebuild elsewhere:
the run is `blocked`, so a human looks, rather than retried.

A long rebuild ends the run `window_closed`; the next window tries again.

No settings.
