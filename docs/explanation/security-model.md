---
title: Security model
description: What runs as root, whom you trust when you install hooks and packages, and what reaches logs and metrics.
category: explanation
tags: [security, root, credentials, trust]
---

# Security model

reboot-orchestrator reboots hosts, stops services and runs commands, so it runs as root. This page says what that
means for what you install and configure.

## What runs as root

`rebootctl` and every unit it ships run as root: they talk to systemd and logind over D-Bus, stop units and reboot the
host. Hook commands run as transient system services, as root unless the hook sets `User=` and `Group=`. Set them for
any hook that doesn't need root: a check that only asks an HTTP API, for one.

A hook file is root's command line. Whoever can write to `/etc/reboot-orchestrator/hooks/`, `/run/…/hooks/`,
`/usr/local/lib/…/hooks/` or `/usr/lib/…/hooks/` can run anything as root at the next run. These directories are
root's, as `/etc/systemd/system/` is; keep them so.

## What you trust

- **The packages.** They come from Matchory's signed apt repository at `deb.matchory.net`; its key's fingerprint is
  in the README and in [Install and upgrade](../guides/install-and-upgrade.md#check-the-key), and `Signed-By` keeps
  that key from signing anything else. The repository accepts a package only with build provenance from this
  project's release workflow at a protected version tag, and the build steps never hold the identity that signs it.
- **The hooks you install.** A contrib package's hook runs as root once the package is installed; that is the point
  of installing it.
- **A FleetLock server**, for availability only: it can hold your reboots back by never granting a slot, and it
  learns each host's derived id and group, not its machine id. It can't make a host reboot: a slot is permission, not
  a command.
- **The services your hooks ask**: Prometheus, Alertmanager, Elasticsearch. A check that can't get a clear answer
  fails closed.

## Credentials

Credentials for contrib packages, a URL with `user:password@`, go into
`/etc/reboot-orchestrator/contrib/<name>.env`, read through the hook's `EnvironmentFile=`; make it readable by root
only. They reach the helper's environment and nothing else: not its command line (visible to every user in
`/proc`), not its reason, not a log line, not a metric label. Reasons and errors name a server only as
scheme://host/path.

## What reaches logs and metrics

A run's outcome and reason go to the journal, to `rebootctl status` and to the `reboot_orchestrator_last_outcome`
metric's `reason` label, which every reader of your metrics sees. A hook's reason is whatever it writes to its reason
file: keep secrets and personal data out of it. Hook output goes to the journal under the hook's unit, readable by
whoever reads the system journal.

## Failing closed

Every gate reboots only on a positive, complete pass: a missing file, an invalid configuration, an unreachable server
or a timeout is a no. An attacker who can only break things (fill a disk, block a port) can delay reboots, never
cause one.
