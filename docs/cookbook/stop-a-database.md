---
title: Stop a database cleanly
description: Stop PostgreSQL in its own order before the reboot, so it shuts down cleanly rather than being killed.
category: guide
tags: [postgresql, database, stop]
---

# Stop a database cleanly

At shutdown, systemd stops PostgreSQL with everything else, within its stop timeout. A stop hook stops it before the
reboot, as part of the run: when it fails, the run calls the reboot off and starts it again.

```ini
[Hook]
Description=Stop PostgreSQL cleanly before the reboot
Phase=stop
Unit=postgresql.service
```

The file: [`contrib/examples/postgresql-stop.hook`](../../contrib/examples/postgresql-stop.hook).

## Why it's safe

All stop units go down together in one systemd transaction, ordered by their own `After=`, as at shutdown. If a stop
fails, every unit already stopped is started again, every drain is restored, and the host doesn't reboot. A unit
killed after its `TimeoutStopSec=` counts as stopped.

## Adjust

- On Debian and Ubuntu, `postgresql.service` stops every cluster (`postgresql@16-main.service` and the others are
  part of it). Name one cluster's unit to stop only that one.
- A database that is a replica of something else: drain it first, then stop it. Patroni:
  [Patroni member](patroni-member.md).
- Order between your services goes into the units (`After=`), not the hooks: shutdown needs it too.
