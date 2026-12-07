---
title: Install and upgrade
description: Add Matchory's apt repository, check its key, install the core and the packages you need, and upgrade.
category: guide
tags: [install, upgrade, apt, packages]
---

# Install and upgrade

At the end, the host has reboot-orchestrator from Matchory's signed apt repository at `deb.matchory.net`, with the
integration packages it needs, and upgrades with the rest of the system. It needs Linux with systemd 252 or newer:
Debian 12 or 13, Ubuntu 24.04 or 26.04, on amd64 or arm64. The apt repository serves Ubuntu 24.04 (`noble`) and 26.04
(`resolute`) only; on Debian, [install from the GitHub Release](#install-without-the-repository).

## Add the repository

```bash
sudo install -d -m 0755 /etc/apt/keyrings
sudo curl -fsSLo /etc/apt/keyrings/matchory.asc https://deb.matchory.net/matchory.asc
```

### Check the key

```bash
sudo apt update && sudo apt install gpg
gpg --show-keys /etc/apt/keyrings/matchory.asc
```

The primary key's fingerprint must be Matchory's, as <https://deb.matchory.net> also lists it:

```text
66D739800A0CCBEB13794E328CC95FC53745028A
```

A different fingerprint means the file isn't Matchory's key: delete it and stop.

### Add the source

```bash
sudo tee /etc/apt/sources.list.d/matchory.sources <<EOF
Types: deb
URIs: https://deb.matchory.net
Suites: $(. /etc/os-release && echo "$VERSION_CODENAME")
Components: main
Signed-By: /etc/apt/keyrings/matchory.asc
EOF
sudo apt update
```

`Suites` is the Ubuntu release's codename, `noble` or `resolute`. `Signed-By` limits the key to this source: it can't
sign packages from any other source. The repository also carries other Matchory projects' packages; each package name
belongs to the one project that publishes it, so none of them can replace a reboot-orchestrator package.

### Move from the old repository

Up to 0.1.1, the packages came from the project's own repository at
`https://matchory.github.io/reboot-orchestrator/apt/`, signed with its own release key. That repository is gone, and
`apt update` fails on a host that still lists it. Remove its source and key, then add the new repository as above:

```bash
sudo rm /etc/apt/sources.list.d/reboot-orchestrator.list \
  /etc/apt/keyrings/reboot-orchestrator-archive-keyring.gpg
```

The packages keep their names, so the installed ones upgrade from `deb.matchory.net`, with your configuration, hooks
and state. The new repository's origin is `Matchory`, no longer `reboot-orchestrator`: change it wherever you allowed
the old one, such as unattended-upgrades' `Origins-Pattern`.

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

Each [GitHub Release](https://github.com/matchory/reboot-orchestrator/releases) has the packages and `checksums.txt`.
Each package carries a build provenance attestation from the release workflow, signed by `deb.matchory.net`'s attest
workflow, the same one the apt repository checks before it accepts a package. Check it with the
[GitHub CLI](https://cli.github.com/), then install:

```bash
gh attestation verify reboot-orchestrator_*_amd64.deb --repo matchory/reboot-orchestrator \
  --signer-workflow matchory/deb-repository/.github/workflows/attest.yml
sudo apt install ./reboot-orchestrator_*_amd64.deb
```

The tarballs and `checksums.txt` carry an attestation from the release workflow itself:
`gh attestation verify checksums.txt --repo matchory/reboot-orchestrator`. Releases up to 0.1.1 have neither; their
`checksums.txt.asc` is signed with the old release key.

## Upgrade

The packages upgrade with the rest of the system (`apt upgrade`, or unattended-upgrades once you add the repository's
origin, `Matchory`). An upgrade keeps the state in `/var/lib/reboot-orchestrator/`, your configuration and your
hooks. A run in progress makes the package's removal refuse, so an upgrade never pulls the binary out from under a
reboot.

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
