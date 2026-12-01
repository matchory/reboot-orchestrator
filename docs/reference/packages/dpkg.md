---
title: reboot-orchestrator-dpkg
description: Hold the reboot while dpkg or unattended-upgrades runs, and block it when dpkg left a package unfinished.
category: reference
tags: [dpkg, apt, unattended-upgrades, precondition]
---

# reboot-orchestrator-dpkg

Holds the reboot while dpkg is at work, and blocks it when dpkg left the
host half-updated. A reboot then can leave a kernel without its initramfs.
Only on hosts with dpkg (`ConditionPathExists=/var/lib/dpkg/status`).

- Exit 75 while a process holds `/var/lib/dpkg/lock-frontend` or
  `/var/lib/dpkg/lock`, or `apt-daily-upgrade.service` (unattended-upgrades)
  is running. The lock is only tested, never taken, so an apt run that starts
  meanwhile is not disturbed.
- Exit 1 if dpkg was interrupted (a file in `/var/lib/dpkg/updates/`), or a
  package is in any state but installed, not installed or config files left
  (half-installed, unpacked, half-configured, triggers pending or awaited,
  or flagged for reinstall). The reason names up to three. `sudo dpkg
  --configure -a` usually clears it.

No settings.
