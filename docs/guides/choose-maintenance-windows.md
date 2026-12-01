---
title: Choose maintenance windows
description: Decide when hosts may reboot, spread them out, and handle time zones and daylight saving time.
category: guide
tags: [maintenance window, schedule, timezone, dst]
---

# Choose maintenance windows

A maintenance window is when a run may start and how long it may keep trying. At the end, each host has windows that
fit its service, starts at a random point in them so hosts don't move in lockstep, and keeps doing so across clock
changes. Every key used here is in [Configuration](../reference/configuration.md#reboot).

## Set the windows

```ini
# /etc/reboot-orchestrator/reboot-orchestrator.conf.d/50-window.conf
[Reboot]
MaintenanceWindow=Mon..Thu 01:00 3h
MaintenanceWindow=Sat,Sun 03:00 5h
TimeZone=Europe/Berlin
```

The first `MaintenanceWindow=` replaces the default (`01:00 3h`), later ones add to it. Weekdays name the day the
window starts: `Fri 23:00 4h` runs into Saturday.

```bash
sudo rebootctl verify
sudo systemctl daemon-reload
systemctl list-timers reboot-orchestrator.timer
```

The timer's schedule comes from the windows through a generator, so changes take effect on `daemon-reload`.
`list-timers` shows the next start.

## Make the window long enough

A run retries temporary failures (a busy cluster, a running backup) every `RetryIntervalSec` until less than
`CutoffSec` of the window is left, then ends `window_closed` and waits for the next window. The default cutoff is
`DrainSec` plus `PreRebootDelaySec` (30 minutes 40 seconds), so the last drain can still finish inside the window.

Give a window at least an hour more than the cutoff when its preconditions often defer. A rebuild or a long backup
that outlasts every window holds the host until it ends; `RebootOrchestratorRebootOverdue` tells you after a week.

## Spread the starts

`RandomizedDelaySec` spreads each host's start over the window, so a hundred hosts with the same window don't all ask
the fleet lock at once. Its default is the shortest window, minus the cutoff, minus `PreconditionSec`: the latest
start still leaves room for the preconditions and the drains. Set it lower to start earlier in the window, or to 0 to
start on the minute.

Hosts that serve the same thing should share a [fleet lock](coordinate-a-fleet.md) as well: random starts make
collisions rare, a lock makes them impossible.

## Time zones and daylight saving time

`TimeZone=` names the zone the windows are in; the default is `UTC`, and `Local` is rejected because it would depend
on each host's setting. A window's start is wall-clock time in that zone, its length absolute time. On the day the
clocks change, the start moves with the clock and a window spanning the change ends an hour earlier or later by the
clock.

Keep window starts out of the hour the clocks skip or repeat (02:00 to 03:00 in most of Europe), or use `UTC` if a
shifted window matters.

## Check it worked

```bash
sudo rebootctl status
```

shows the windows and whether the host is inside one now.
