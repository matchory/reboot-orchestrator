---
title: Install and upgrade
description: Add the apt repository, check its key, install the core and the packages you need, and upgrade.
category: guide
tags: [install, upgrade, apt, packages]
---

# Install and upgrade

At the end, the host has reboot-orchestrator from the signed apt repository, with the integration packages it needs,
and upgrades with the rest of the system. It needs Linux with systemd 252 or newer: Debian 12 or 13, Ubuntu 24.04 or
26.04, on amd64 or arm64.

## Add the repository

```bash
sudo install -d -m 0755 /etc/apt/keyrings
sudo curl -fsSLo /etc/apt/keyrings/reboot-orchestrator-archive-keyring.gpg \
  https://matchory.github.io/reboot-orchestrator/apt/reboot-orchestrator-archive-keyring.gpg
```

### Check the key

```bash
sudo apt update && sudo apt install gpg
gpg --show-keys /etc/apt/keyrings/reboot-orchestrator-archive-keyring.gpg
```

The fingerprint must be the release key's:

```text
4603E7BF38C37A777ED68161D37C0F361E5866D3
```

A different fingerprint means the file isn't the project's key: delete it and stop.

### Add the source

```bash
echo 'deb [signed-by=/etc/apt/keyrings/reboot-orchestrator-archive-keyring.gpg] https://matchory.github.io/reboot-orchestrator/apt/ stable main' |
  sudo tee /etc/apt/sources.list.d/reboot-orchestrator.list
sudo apt update
```

`signed-by=` limits the key to this repository: it can't sign packages from any other source.

## Install

```bash
sudo apt install reboot-orchestrator
```

Then the packages for what runs on the host; each one, once installed, gates or drains that service. Which to pick:
[Packages](../reference/packages/overview.md).

```bash
sudo apt install reboot-orchestrator-dpkg reboot-orchestrator-storage
```

Installing changes nothing about when the host reboots. The package enables the restore, health-check and metrics
units, never `reboot-orchestrator.timer`; enabling that timer turns reboots on, as in
[Getting started](../getting-started.md#6-turn-it-on).

## Install without the repository

Each [GitHub Release](https://github.com/matchory/reboot-orchestrator/releases) has the packages and a signed
`checksums.txt`. With `checksums.txt`, `checksums.txt.asc` and the downloaded files in the current directory, check
them against the keyring above (`--keyring` needs a path with a `/`, or gpg looks in `~/.gnupg`):

```bash
gpg --no-default-keyring --keyring /etc/apt/keyrings/reboot-orchestrator-archive-keyring.gpg \
  --verify checksums.txt.asc checksums.txt
sha256sum --check --ignore-missing checksums.txt
sudo apt install ./reboot-orchestrator_*_amd64.deb
```

## Upgrade

The packages upgrade with the rest of the system (`apt upgrade`, or unattended-upgrades once you add the repository's
origin). An upgrade keeps the state in `/var/lib/reboot-orchestrator/`, your configuration and your hooks. A run in
progress makes the package's removal refuse, so an upgrade never pulls the binary out from under a reboot.

Releases follow semantic versioning. Configuration keys, the hook contract, the command, unit and target names and
metric names are frozen from 1.0.

## Check it worked

```bash
sudo rebootctl verify
sudo rebootctl status
```

`verify` prints `ok`; `status` shows the timer, the window and the last outcome.

## Remove

```bash
sudo apt remove reboot-orchestrator
```

disables and stops every unit; `apt purge` also removes the configuration. The state in `/var/lib/reboot-orchestrator/`
stays until you delete it.
