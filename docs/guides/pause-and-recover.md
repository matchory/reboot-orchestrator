---
title: Pause and recover
description: Hold a host for a while, and bring back a host that stayed up, kept a drain or kept the fleet lock.
category: guide
tags: [pause, recovery, fleet lock, operations]
---

# Pause and recover

How to hold a host on purpose, and how to clear each state a run can leave behind. Start with what the host says:

```bash
sudo rebootctl status
```

It shows whether the host is paused, whether a reboot is required, pending restores, the last outcome and reason,
and whether it holds the fleet lock.

## Pause a host

```bash
sudo rebootctl pause --reason "database migration until Friday"
sudo rebootctl unpause
```

While paused, runs end `paused` and nothing reboots. The pause is a state file, so configuration management that
re-enables the timer can't undo it, and it lasts until `unpause`; `RebootOrchestratorPaused` reminds you after 24
hours. A host that should never reboot itself keeps its timer disabled instead.

## Reboot now

```bash
sudo rebootctl run --ignore-maintenance-window
```

runs every gate except the window, once, without retrying temporary failures. To reboot whatever the hooks say, use
`systemctl reboot`: the restores and the health check still run after the boot.

## The host stayed up after a reboot call

When the reboot call returned an error while the host seemed to be shutting down, the run keeps everything as for a
reboot: the stop units stay stopped, the drains stay in place, the fleet lock stays held. If the host then stays up,
nothing undoes that by itself: every run ends `blocked` ("restore pending", then "fleet lock still held").

Either reboot by hand, which lets the restores and the health check finish as after any reboot:

```bash
sudo systemctl reboot
```

or undo the attempt:

```bash
sudo rebootctl restore
sudo systemctl start <the stop units>
sudo rebootctl release-lock
```

The stop units are the `Unit=` of the stop hooks (`rebootctl cat <hook>`) and the units
`systemctl show -p Wants reboot-orchestrator-stop.target` lists.

## A restore keeps failing

A drain record stays until its restore exits 0, and every run stays `blocked` on "restore pending" meanwhile. First
find out why:

```bash
journalctl -u 'reboot-orchestrator-drain-restore-*' -b
```

When it merely failed (the service was slow, the cluster was busy), fix the cause and run `sudo rebootctl restore`, or
let `reboot-orchestrator-restore.service` retry. Only when the restore can never succeed (the hook or the service is
gone for good), drop the record without running it:

```bash
sudo rebootctl forget-drain <hook>
```

What the drain took stays drained; undo it by hand if it still matters.

## Release a fleet lock

A host whose health check failed keeps its lock, and its group stops rebooting. The health check keeps retrying, so
once the cause is fixed it passes and releases the lock by itself. To release it by hand, after deciding the host is
fine:

```bash
sudo rebootctl release-lock
```

When the server can't be asked (it is gone, its URL was removed, the configuration is invalid), clear only the local
record, then free the slot on the server itself:

```bash
sudo rebootctl release-lock --forget
```

`restore`, `release-lock` and `forget-drain` refuse while a run is in progress; `release-lock` and `forget-drain` also
while a health check is. None of them waits.
