---
title: Wait for a backup
description: Hold the reboot while a backup runs, and reboot once it has finished.
category: guide
tags: [backup, precondition, defer-while-active]
---

# Wait for a backup

A reboot in the middle of a backup kills the backup, and the next one starts over. This precondition holds the
reboot while a backup unit is active, and lets it go once the backup ends.

```ini
[Hook]
Description=No backup is running
Phase=precondition
ExecStart=/usr/bin/rebootctl defer-while-active 'backup-*.service' 'borgmatic.service' 'restic-*.service'
```

The file: [`contrib/examples/backup.hook`](../../contrib/examples/backup.hook).

## Why it's safe

[`rebootctl defer-while-active`](../reference/commands.md#defer-while-active) exits 75 while a unit matching one of
the globs is active or activating, naming it in the reason: the run retries every `RetryIntervalSec` until the backup
ends or the window's cutoff passes. If systemd can't be asked, it exits 1, and the run is blocked rather than let
through.

## Adjust

- Name your backup units. Globs follow systemd's patterns: `'backup-*.service'`, `'pgbackrest-*.service'`.
- A backup that outlasts the whole window holds the host until it ends: move the backup's timer or widen the
  [window](../guides/choose-maintenance-windows.md#make-the-window-long-enough).
- A backup that isn't a systemd unit (a cron job, a process on another host) needs its own check: a precondition
  that exits 75 while it runs ([Write a hook](../guides/write-a-hook.md#a-precondition)).
