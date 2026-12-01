---
title: Write a hook
description: Write a precondition, drain or health check for your own service, in any language, and try it before a real reboot.
category: guide
tags: [hooks, drain, restore, test-hook]
---

# Write a hook

At the end, your service takes part in every reboot: a precondition that says when a reboot is safe, a drain that
moves work off the host and a restore that puts it back, or a health check after the boot. You'll have tried each
part with `rebootctl test-hook` before any real reboot. First check the [cookbook](../cookbook/faq.md): your service
may have a tested hook already.

A hook is a `.hook` file that runs any program. The program follows a small contract: exit 0 for done, 75 for "not
now, try again", anything else for failed, and write one line of reason to `$REBOOT_ORCHESTRATOR_REASON_FILE` when it
doesn't pass. Every detail is in the [hook contract](../reference/hook-contract.md); every key of the file, in
[Hook files](../reference/hook-files.md).

## Pick the phase

| You want to | Phase | Undone by |
| --- | --- | --- |
| Hold the reboot while something must not be interrupted | `precondition` | nothing: a precondition changes nothing |
| Move work or traffic off the host first | `drain` | its `ExecRestore=` |
| Shut a service down cleanly, in its own order | `stop` | started again by the runner if the reboot is aborted |
| Prove the host works again after the boot | `health` | — |

## A precondition

```ini
# /etc/reboot-orchestrator/hooks/backup.hook
[Hook]
Description=No backup is running
Phase=precondition
ExecStart=/usr/bin/rebootctl defer-while-active 'backup-*.service'
```

A precondition must not change anything: `run --dry-run` runs it too. Exit 75 while the condition will clear by itself
(a backup ends), anything else when a human has to act: that blocks the host for the whole window and counts towards
`RebootOrchestratorUnsuccessfulRuns`.

## A drain and its restore

Start from a skeleton: [`skeleton.sh`](../../contrib/examples/skeleton.sh) or, standard library only,
[`skeleton.py`](../../contrib/examples/skeleton.py). Each is a complete drain hook; you replace four small functions
with your service's commands. Install one, with a hook file named after your service:

```bash
sudo install -m 0755 skeleton.py /usr/local/libexec/myservice-reboot
sudo tee /etc/reboot-orchestrator/hooks/myservice.hook <<'EOF2'
[Hook]
Description=Drain myservice
Phase=drain
ExecStart=/usr/local/libexec/myservice-reboot drain
ExecRestore=/usr/local/libexec/myservice-reboot restore
TimeoutSec=10min
EOF2
sudo rebootctl verify
```

A restore is where hooks go wrong. It must:

- **be safe to run twice**, and after a drain that did nothing or stopped halfway: an aborted attempt runs it right
  away, and a failing restore is retried;
- **wait for the service**: after a reboot it runs early in boot, before your service has started, and after an
  aborted attempt the runner may have just started it again;
- **leave an operator's drain alone**: when the drain finds the service already drained by hand, it records that in
  `$STATE_DIRECTORY` and the restore leaves it drained.

`REBOOT_ORCHESTRATOR_RESTORE` tells the restore whether the host rebooted (`after-boot`) or the attempt was aborted
(`aborted`). The skeletons wait for the service in both cases, which takes no time when it is already up; most
restores need nothing more.

The command runs as a system service, not from your shell: working directory `/`, no `HOME` unless you set `User=`,
systemd's default `PATH`. A tool that reads its credentials from `$HOME` needs `User=` or an `EnvironmentFile=`
([the environment](../reference/hook-contract.md#the-environment-a-command-gets)).

## Try it

```bash
sudo rebootctl test-hook myservice.hook                         # the drain
sudo rebootctl test-hook myservice.hook --restore --after-boot  # its restore, as after a reboot
sudo rebootctl test-hook myservice.hook --restore               # and again, as after an aborted attempt
```

Each runs exactly as a real run would, as the same transient unit with the same environment and timeout, and prints
`pass`, `temporary failure: …` or `failure: …`. Its output is in the journal:
`journalctl -u 'reboot-orchestrator-drain-*'`.

`test-hook` records nothing, so a drain it runs stays in effect until you run the restore. Run the restore twice: the
second run must pass too. Then drain the service by hand, run the drain and the restore, and check it is still
drained.

## Order and timeouts

Hooks of a phase run in name order unless `After=` or `Before=` say otherwise; a drain may wait for another
(`After=swarm-auto-drain.hook`) or for a unit (`After=postgresql.service`). `TimeoutSec=` shortens the phase's
ceiling; a hook killed at its timeout counts as failed, and a drain's restore still runs.

## Ship it

Put the hook file in `/usr/lib/reboot-orchestrator/hooks/` of your service's own package, so it arrives with the
service and an administrator can override or mask it under `/etc/reboot-orchestrator/hooks/`. Use
`ConditionPathExists=` to skip it where the service isn't configured.

## Check it worked

```bash
sudo rebootctl run --dry-run --ignore-maintenance-window
```

lists your hook in its phase. The first real reboot shows each hook's run in the journal, under its unit.
