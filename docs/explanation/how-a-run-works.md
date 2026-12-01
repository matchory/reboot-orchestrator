---
title: How a run works
description: The gates a run passes before it reboots, how it retries, and why every gate fails closed.
category: explanation
tags: [run, gates, retries, cutoff]
---

# How a run works

A run is one start of `rebootctl run`, usually by `reboot-orchestrator.timer` at a maintenance window. It reboots the
host only after every gate passes; any gate that can't give a clear yes stops it. Installing the package starts no
run: enabling the timer does.

```mermaid
flowchart TD
    A[paused?] -->|no| B[configuration valid?]
    B -->|yes| C[reboot required?]
    C -->|yes| D[hooks valid, RequireHooks met?]
    D -->|yes| E[shutdown inhibitor held?]
    E -->|no| F[preconditions pass?]
    F -->|yes| G[inside the window, cutoff not reached?]
    G -->|yes| H[take the fleet lock]
    H --> I[drains]
    I --> J[announce, PreRebootDelaySec]
    J --> K[stop batch]
    K --> L[reboot]
    E -->|yes| R[temporary failure]
    F -->|75| R
    H -->|busy| R
    I -->|75| R
    R -->|after RetryIntervalSec, from the top| A
```

## The gates

1. **Paused**: an operator's hold ends the run `paused`.
2. **Configuration**: an invalid configuration ends it `failed`; nothing guesses at what you meant.
3. **Sentinel**: no reboot required ends it `not_required`.
4. **Hooks**: an invalid hook file, an ordering cycle, or a phase `RequireHooks=` names without a hook ends it
   `blocked`. A host whose hooks went missing doesn't reboot unprotected.
5. **Inhibitors**: a shutdown inhibitor in mode `block` or `block-weak` (`systemd-inhibit --list`) is a temporary
   failure. Any program, or a login session through `pam_systemd`'s `inhibit=`, can hold the host up this way.
6. **Preconditions**: each must exit 0; 75 is a temporary failure, anything else ends the run `blocked`.
7. **Window**: the run must be inside a maintenance window with at least `CutoffSec` left. This is the last gate
   before anything changes, so a run that starts late still checks everything first.

Then the run changes things, in order: it takes the fleet lock, runs the drains, writes the announce metric and waits
`PreRebootDelaySec`, stops the stop units in one batch, checks the inhibitors again, records the boot ID and asks
logind to reboot. Anything failing from here on is undone before the run ends: stopped units start again, every drain
that started is restored, most recent first, and the fleet lock is released once the host is back as it was
([Drains and restores](drains-and-restores.md)).

## Temporary failures and the cutoff

A temporary failure (a precondition's or drain's 75, an inhibitor, a busy fleet lock) is retried from the top every
`RetryIntervalSec`. The run stops retrying when less than `CutoffSec` of its window would be left, and ends
`window_closed`: the next window tries again. The cutoff defaults to `DrainSec` plus `PreRebootDelaySec`, so a drain
that starts in time can also finish in time.

`window_closed` doesn't count as an unsuccessful run, `blocked` and `failed` do: a cluster that is busy every night
isn't a fault, a precondition that says no is a decision someone should see.

## Failing closed

Every gate answers yes only on a positive, complete pass. A missing file, a timeout, an unreadable answer, a server
that can't be reached: each is a no. A reboot you didn't get costs a window; a reboot you shouldn't have got can cost
a cluster.

## After the boot

`reboot-orchestrator-restore.service` runs the pending restores early in boot. Then
`reboot-orchestrator-health-check.service` proves the reboot: the boot ID must have changed, no restore may be
pending, no unit may have failed (`FailOnFailedUnits=yes`), and the health hooks must pass, retried until
`HealthCheckSec`. It waits for NTP sync before recording the success, so the timestamp is right, then releases the
fleet lock.
