---
title: reboot-orchestrator-logged-in-users
description: Defer the reboot while someone is logged in, and tell them it is waiting.
category: reference
tags: [logind, users, precondition]
---

# reboot-orchestrator-logged-in-users

Defers the reboot (exit 75) while anyone is logged in: a logind session of
class `user` that is not closing and has a TTY or a remote host. Each such
attempt also sends a `wall` message telling the users a reboot waits for them
to log out, except in `run --dry-run`. Exit 1 if logind cannot be queried. No settings.

To let the reboot proceed anyway, until it happens:

```sh
sudo touch /run/reboot-orchestrator/allow-logged-in-users
```

The file is in `/run`, so the override ends with the reboot.

The native alternative, on systemd 262 and newer, is `pam_systemd`'s
`inhibit=` option: each login then holds a shutdown inhibitor, which the run
honours like any other. See pam_systemd(8).
