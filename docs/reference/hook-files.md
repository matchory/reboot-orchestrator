---
title: Hook files
description: Where hook files live, every key they take, drop-ins, masking and the order hooks run in.
category: reference
tags: [hooks, files, keys]
---

# Hook files

A hook is one piece of work in one phase of a reboot: a `.hook` file, or an ordinary systemd unit wanted by the
phase's [target](hook-contract.md#target-members). What a hook's command must do is in the
[hook contract](hook-contract.md); how to write one, in [Write a hook](../guides/write-a-hook.md). File format, key
names and target names are public API from 1.0.

```ini
# /usr/lib/reboot-orchestrator/hooks/elasticsearch.hook
[Hook]
Description=Drain this Elasticsearch node
Phase=drain
ExecStart=/usr/libexec/es-reboot drain
ExecRestore=/usr/libexec/es-reboot restore
TimeoutSec=30min
After=swarm.hook
ConditionPathExists=/etc/elasticsearch
EnvironmentFile=-/etc/es-reboot/env
```

## Directories

Highest priority first:

| Directory | For |
| --- | --- |
| `/etc/reboot-orchestrator/hooks/` | the administrator |
| `/run/reboot-orchestrator/hooks/` | runtime, gone after a reboot |
| `/usr/local/lib/reboot-orchestrator/hooks/` | local installs |
| `/usr/lib/reboot-orchestrator/hooks/` | packages |

A file hides a file of the same name in lower directories. Names match `[a-z0-9@._-]+\.hook`.

## Drop-ins and masking

As with unit files:

- `x.hook.d/*.conf` drop-ins from every directory are applied in file-name order, to change single keys.
- A symlink to `/dev/null`, or an empty file, of the same name in a higher directory masks the hook:
  `ln -s /dev/null /etc/reboot-orchestrator/hooks/x.hook`.

[`rebootctl cat x.hook`](commands.md#cat) shows the merged hook, [`rebootctl verify`](commands.md#verify) checks
every hook, and [`rebootctl run --dry-run`](commands.md#run) lists the hooks per phase in the order they run.

## Keys

All keys are in the `[Hook]` section. Unknown keys and sections are errors.

### `Description=`

| Phases | Required |
| --- | --- |
| all | no |

Shown in logs and in `run --dry-run`.

### `Phase=`

| Phases | Required |
| --- | --- |
| — | yes |

`precondition`, `drain`, `stop` or `health`.

### `ExecStart=`

| Phases | Required |
| --- | --- |
| precondition, drain, health | yes |

The command. It uses systemd's command-line quoting, with no shell and no specifiers; a hook that wants a shell runs
`/bin/sh -c '…'`.

### `ExecRestore=`

| Phases | Required |
| --- | --- |
| drain | yes |

The command that undoes the drain. Same syntax as `ExecStart=`.

### `Unit=`

| Phases | Required |
| --- | --- |
| stop | yes |

The unit to stop. A stop hook takes no other keys except `Description=` and `ConditionPathExists=`.

### `TimeoutSec=`

| Phases | Default |
| --- | --- |
| precondition, drain, health | the phase's ceiling in [`[Timeouts]`](configuration.md#preconditionsec-drainsec-healthsec) |

Shortens the phase's ceiling for this hook. Longer than the ceiling is an error.

### `After=`, `Before=`

| Phases | Repeatable |
| --- | --- |
| precondition, drain, health | yes |

Hook names (`x.hook`) or unit names of target members. They order hooks within the phase only.

### `ConditionPathExists=`

| Phases | Repeatable |
| --- | --- |
| all | yes |

`!` negates. If any condition is false, the hook is skipped, not failed, and `run --dry-run` lists it as skipped.

### `EnvironmentFile=`

| Phases |
| --- |
| precondition, drain, health |

As in systemd; a leading `-` makes the file optional.

### `User=`, `Group=`

| Phases | Default |
| --- | --- |
| precondition, drain, health | `root` |

Run the command as this user and group.

## Ordering

Within a phase, hooks and target members run in the order their `After=` and `Before=` give (a topological sort),
ties by name. Units' own `After=` and `Before=` between each other count too, and a hook may order itself against a
unit (`After=postgresql.service`). Edges to hooks of other phases are ignored. A cycle, an `After=` naming nothing
known, or any invalid hook file makes the run end `blocked` before any hook runs.

Stop units are not ordered by hooks: they are stopped in one batch, ordered by the units' own `After=`
([Hook contract](hook-contract.md#stops)).
