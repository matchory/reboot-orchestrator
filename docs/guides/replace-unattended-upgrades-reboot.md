---
title: Replace unattended-upgrades' reboot
description: Keep unattended-upgrades installing updates, and let reboot-orchestrator do the reboots safely.
category: guide
tags: [unattended-upgrades, apt, security updates]
---

# Replace unattended-upgrades' reboot

unattended-upgrades can reboot a host after an update (`Automatic-Reboot`), at a fixed time, with no check of what
runs on it. At the end of this guide it still installs the updates, and reboot-orchestrator does the reboot: in your
window, after your checks, one host of a group at a time.

## Turn off unattended-upgrades' reboot

```text
# /etc/apt/apt.conf.d/52unattended-upgrades-local
Unattended-Upgrade::Automatic-Reboot "false";
```

Updates keep arriving as before. When one needs a reboot (a new kernel, a new libc), its package creates
`/run/reboot-required`, the file reboot-orchestrator watches by default.

## Install reboot-orchestrator and the dpkg package

```bash
sudo apt install reboot-orchestrator reboot-orchestrator-dpkg
```

[`reboot-orchestrator-dpkg`](../reference/packages/dpkg.md) holds the reboot while dpkg or unattended-upgrades runs,
and blocks it when an interrupted run left a package unfinished: a kernel whose initramfs was never built is how a
reboot after an update fails to come back. unattended-upgrades takes only a delay inhibitor, which a reboot doesn't
wait for, so without this package a reboot can land in the middle of an upgrade.

## Pick the window after the upgrades

`apt-daily-upgrade.timer` runs unattended-upgrades around 06:00 by default, with a random delay of up to an hour.
Put the maintenance window after it, or move the upgrade before the window:

```ini
# /etc/reboot-orchestrator/reboot-orchestrator.conf.d/50-window.conf
[Reboot]
MaintenanceWindow=Mon..Fri 08:00 2h
TimeZone=Europe/Berlin
```

How long and how wide: [Choose maintenance windows](choose-maintenance-windows.md).

## Turn it on

```bash
sudo rebootctl verify
sudo systemctl daemon-reload
sudo systemctl enable --now reboot-orchestrator.timer
```

## Check it worked

After the next update that needs a reboot, `rebootctl status` shows the reboot required since then, and the next
window's run reboots the host. With [metrics](monitor.md), `RebootOrchestratorRebootOverdue` tells you when a host
needed a reboot for a week and didn't get one.
