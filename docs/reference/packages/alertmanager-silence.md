---
title: reboot-orchestrator-alertmanager-silence
description: Silence the host's alerts in Alertmanager while it reboots.
category: reference
tags: [alertmanager, silence, drain]
---

# reboot-orchestrator-alertmanager-silence

Silences the host's alerts in Alertmanager while it reboots, so the reboot
pages no one. Its drain creates the silence; its restore ends it.

- **Drain:** a silence for `ALERTMANAGER_MATCHERS`, created by
  `reboot-orchestrator`, ending after `ALERTMANAGER_SILENCE_DURATION`. The
  silence ends by itself, so a host that never comes back does not stay
  silenced. Its ID goes into the hook's `$STATE_DIRECTORY`.
- **Restore after an aborted attempt** (`REBOOT_ORCHESTRATOR_RESTORE=aborted`):
  the host did not reboot, so the silence is expired at once. If the stop
  batch had already stopped units, alerts from their restart may still fire.
- **Restore after the reboot:** the restore runs early in boot, before the
  host's services are back, so the silence is set to end
  `ALERTMANAGER_SILENCE_GRACE` from now instead (never later than it would
  have ended anyway). Alerts that still fire after that are real.
- A silence that is gone or already over needs nothing: the restore exits 0.
- Alertmanager unreachable, a status other than 2xx, or no answer within 30
  seconds: exit 1. A drain that fails is restored and the run fails, as with
  `-prometheus`: an unreachable monitoring system holds reboots back.

Its name sorts first among the shipped drains, so it drains first and
restores last: the alerts other drains cause (a cluster turning yellow) are
silenced too. A drain of your own that must come earlier orders itself with
`Before=alertmanager-silence.hook`.

The hook runs only once `/etc/reboot-orchestrator/contrib/alertmanager-silence.env`
exists.

| Variable | Default | Meaning |
|---|---|---|
| `ALERTMANAGER_URL` | required | Base URL, `http` or `https`. `user:password@` in it is sent as basic auth. One instance of an HA cluster is enough: silences are shared. |
| `ALERTMANAGER_MATCHERS` | required | Label matchers as in PromQL, separated by commas. `%H` is replaced by the host name. Empty is an error, since it would silence the fleet. |
| `ALERTMANAGER_SILENCE_DURATION` | `2h` | Longest the silence lasts, a systemd time span. Cover the drains, the reboot and the health check. |
| `ALERTMANAGER_SILENCE_GRACE` | `15m` | How long it lasts once the host is back. |

```sh
# /etc/reboot-orchestrator/contrib/alertmanager-silence.env, mode 0600
ALERTMANAGER_URL=https://reboots:secret@alertmanager.example.com
ALERTMANAGER_MATCHERS=instance=~"%H(:[0-9]+)?"
```

How to write the file and the URL: [Packages](overview.md#settings). Unlike in
[`-prometheus`](prometheus.md), `%H` is quoted in `=~` and `!~` matchers, so the dots of `web-1.example.com` match
only dots; still anchor what follows it, or `%H.*` also matches `web-10`.
