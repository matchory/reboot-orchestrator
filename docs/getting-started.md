---
title: Getting started
description: Install reboot-orchestrator on one test host, add a check, and watch it reboot the host safely.
category: tutorial
tags: [install, tutorial, first reboot]
---

# Getting started

In about fifteen minutes you'll have reboot-orchestrator on one host, a precondition that can hold the reboot back,
and a reboot you started and watched: the host goes down, comes back, and reports itself healthy.

You need a test host you may reboot: a VM is ideal. It runs Ubuntu 24.04 or 26.04, with root access over SSH (on
Debian 12 or 13, install the package as
[Install and upgrade](guides/install-and-upgrade.md#install-without-the-repository) shows, then continue at step 2). Use a host nobody depends on; this tutorial reboots it.

## 1. Install

Add Matchory's apt repository, check its key, and install the core package:

```bash
sudo install -d -m 0755 /etc/apt/keyrings
sudo curl -fsSLo /etc/apt/keyrings/matchory.asc https://deb.matchory.net/matchory.asc
sudo apt update && sudo apt install gpg
gpg --show-keys /etc/apt/keyrings/matchory.asc
```

The primary key's fingerprint gpg shows must be Matchory's, as
[Install and upgrade](guides/install-and-upgrade.md#check-the-key) gives it. Then:

```bash
sudo tee /etc/apt/sources.list.d/matchory.sources <<EOF
Types: deb
URIs: https://deb.matchory.net
Suites: $(. /etc/os-release && echo "$VERSION_CODENAME")
Components: main
Signed-By: /etc/apt/keyrings/matchory.asc
EOF
sudo apt update
sudo apt install reboot-orchestrator
```

Installing changes nothing about when the host reboots: the timer that starts runs stays disabled.

```bash
sudo rebootctl status
```

shows the timer as disabled, no reboot required, and the default maintenance window, 01:00 for 3 hours UTC.

## 2. Add a precondition

A precondition says whether a reboot is safe right now. Yours holds the reboot while the file `/tmp/hold` exists, a
stand-in for "a backup is running":

```bash
sudo tee /etc/reboot-orchestrator/hooks/hold.hook <<'EOF'
[Hook]
Description=No hold file
Phase=precondition
ExecStart=/bin/sh -c 'test ! -e /tmp/hold || { echo "hold file present" > "$REBOOT_ORCHESTRATOR_REASON_FILE"; exit 75; }'
EOF
sudo rebootctl verify
```

`verify` prints `ok`. Exit 75 means "not now, try again later"; any other non-zero exit would block the reboot for
the whole window. Try the hook on its own:

```bash
sudo rebootctl test-hook hold.hook
touch /tmp/hold
sudo rebootctl test-hook hold.hook
```

The first prints `pass`, the second `temporary failure: precondition hold.hook: hold file present`.

## 3. Ask what a run would do

Tell the host it needs a reboot, the way an upgrade does, and do a dry run:

```bash
sudo touch /run/reboot-required
sudo rebootctl run --dry-run --ignore-maintenance-window
```

It lists `hold.hook` under the preconditions and ends with `would not reboot`, because of the hold file. Remove the
file and ask again:

```bash
rm /tmp/hold
sudo rebootctl run --dry-run --ignore-maintenance-window
```

Now it ends with `would reboot`. A dry run changes nothing.

## 4. Reboot

Start a real run. `--ignore-maintenance-window` lets it run now instead of at 01:00:

```bash
sudo rebootctl run --ignore-maintenance-window
```

The host announces the reboot, waits 40 seconds (`PreRebootDelaySec`), and reboots. Your SSH session drops.

## 5. Check it came back healthy

Log in again:

```bash
sudo rebootctl status
journalctl -u reboot-orchestrator-health-check.service -b
```

`status` shows the last outcome `rebooting` and the reboot's time; the health check's journal ends with it passing.
After the boot, the health check confirmed that the host really rebooted (its boot ID changed), that no unit failed,
and that no drain was left to restore.

## 6. Turn it on

To let the host reboot itself from now on, in its maintenance window, enable the timer:

```bash
sudo systemctl enable --now reboot-orchestrator.timer
systemctl list-timers reboot-orchestrator.timer
```

Whenever `/run/reboot-required` appears, the next window's run reboots the host, once your precondition passes.

## Next

- Pick real windows: [Choose maintenance windows](guides/choose-maintenance-windows.md).
- Protect a real service: find it in the [cookbook](cookbook/faq.md), or [write a hook](guides/write-a-hook.md).
- Reboot more than one host safely: [Coordinate a fleet](guides/coordinate-a-fleet.md).
- Remove the test hook: `sudo rm /etc/reboot-orchestrator/hooks/hold.hook`.
