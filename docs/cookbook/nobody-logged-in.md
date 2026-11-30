---
title: Nobody logged in
description: Hold the reboot while someone is logged in, and tell them a reboot is waiting.
category: guide
tags: [logind, ssh, users, precondition]
---

# Nobody logged in

A reboot under someone's SSH session loses their work. Install the package that holds the reboot while anyone is
logged in:

```bash
sudo apt install reboot-orchestrator-logged-in-users
```

It defers (exit 75) while a user session with a terminal or a remote host is open, and sends those users a `wall`
message that a reboot is waiting for them to log out. Facts and the override file:
[logged-in-users](../reference/packages/logged-in-users.md).

## When to use it

On hosts people log into interactively. On hosts where a session is routine (a monitoring login, an Ansible run),
the reboot waits for each one; there the override, `touch /run/reboot-orchestrator/allow-logged-in-users`, lets the
reboot go until the next boot.

## Instead

With systemd 262 or newer, `pam_systemd`'s `inhibit=` option makes a login session hold a shutdown inhibitor itself,
which every run honours: no package needed.
