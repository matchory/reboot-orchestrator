# Writing hooks

A hook is one piece of work in one phase of a reboot. Service owners write
hooks for their own services, in any language, and ship them in their own
packages. The contract on this page (exit codes, environment, file format,
target names) is public API from 1.0 and follows semantic versioning.

| Phase | Runs | Purpose |
|---|---|---|
| `precondition` | Before anything changes | Is a reboot safe now? Must not change state. |
| `drain` | After the fleet lock is taken | Move work and traffic off the host. Has a restore. |
| `stop` | After the drains and the pre-reboot delay | Stop a unit before the reboot. |
| `health` | After the boot | Is the host healthy again? |

There are two ways to join a phase: a `.hook` file, or (for precondition,
stop and health) an ordinary systemd unit wanted by the phase's target. A
drain is always a `.hook` file, because it needs a restore.

## Hook files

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

Hooks are found in these directories, highest priority first:

1. `/etc/reboot-orchestrator/hooks/` (the administrator's)
2. `/run/reboot-orchestrator/hooks/` (runtime)
3. `/usr/local/lib/reboot-orchestrator/hooks/` (locally installed)
4. `/usr/lib/reboot-orchestrator/hooks/` (packages)

A file hides a file of the same name in lower directories. Names match
`[a-z0-9@._-]+\.hook`. As with unit files:

- `x.hook.d/*.conf` drop-ins from every directory are applied in file-name
  order, to change single keys.
- A symlink to `/dev/null`, or an empty file, of the same name in a higher
  directory masks the hook: `ln -s /dev/null /etc/reboot-orchestrator/hooks/x.hook`.

`rebootctl cat x.hook` shows the merged hook with its drop-ins,
`rebootctl verify` checks every hook, and
`rebootctl run --dry-run` lists the hooks per phase in the order
they would run.

### Keys

| Key | Phases | Meaning |
|---|---|---|
| `Description=` | all | Shown in logs and `run --dry-run`. |
| `Phase=` | — | `precondition`, `drain`, `stop` or `health`. Required. |
| `ExecStart=` | precondition, drain, health | The command. Required there. |
| `ExecRestore=` | drain | Undoes the drain. Required there. |
| `Unit=` | stop | The unit to stop. Required there; a stop hook takes no other keys except `Description=` and `ConditionPathExists=`. |
| `TimeoutSec=` | not stop | Shortens the phase's ceiling from `[Timeouts]`. Longer than the ceiling is an error. Without it, the ceiling applies. |
| `After=`, `Before=` | not stop | Hook names (`x.hook`) or unit names of target members. Ordering only within the phase. |
| `ConditionPathExists=` | all | Repeatable; `!` negates. If false, the hook is skipped, not failed. |
| `EnvironmentFile=` | not stop | As in systemd; a leading `-` makes it optional. |
| `User=`, `Group=` | not stop | Run the command as this user and group. Default root. |

Commands use systemd's command-line quoting. There is no shell and there are
no specifiers; a hook that wants a shell runs `/bin/sh -c '…'`.

### How a hook runs

Each command runs as a transient systemd service,
`reboot-orchestrator-<phase>-<action>-<hook>.service` (action `start` or
`restore`, the hook's name without `.hook`, escaped as `systemd-escape`
does). Its output is in the journal under that unit:

```sh
journalctl -u 'reboot-orchestrator-drain-*'
```

The unit is killed, cgroup and all, when its timeout runs out, and removed
once it exits, so it leaves no failed unit behind. The command gets:

| Variable | Value |
|---|---|
| `REBOOT_ORCHESTRATOR_PHASE` | The phase. |
| `REBOOT_ORCHESTRATOR_ACTION` | `start`, or `restore` for `ExecRestore=`. |
| `REBOOT_ORCHESTRATOR_REASON_FILE` | Where to write a reason (below). |
| `REBOOT_ORCHESTRATOR_DRY_RUN` | `1` in `run --dry-run`, unset otherwise. |
| `REBOOT_ORCHESTRATOR_RESTORE` | For a restore only: `aborted` or `after-boot` (below). |
| `STATE_DIRECTORY` | A directory of its own under `/var/lib/reboot-orchestrator/hooks/` that survives the reboot. |

### The environment a command gets

The command runs as a system service, not as a child of `rebootctl`, so it
inherits nothing from the shell that started a run:

- working directory `/`, stdin `/dev/null`, stdout and stderr to the
  journal;
- systemd's default `PATH` for services (`/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin`);
- `HOME`, `USER`, `LOGNAME` and `SHELL` only with `User=`. A tool that
  looks for its config or credentials under `$HOME` (`kubectl`, `nomad`,
  `consul`, RabbitMQ's Erlang cookie) needs `User=`, an `EnvironmentFile=`
  or an explicit path;
- the variables above, plus those from `EnvironmentFile=`.

A restore after a reboot runs from `reboot-orchestrator-restore.service`,
which starts after `network-online.target` but does not wait for
`multi-user.target`: the service the restore puts back may not be up yet,
which is why a restore waits for it.

### Trying a hook

`rebootctl test-hook` runs one hook as a run would: the same transient unit,
environment, `$STATE_DIRECTORY` and timeout. It prints `pass`,
`temporary failure: <reason>` or `failure: <reason>` and exits 0, 75 or 1
to match:

```sh
sudo rebootctl test-hook elasticsearch.hook                          # the drain
sudo rebootctl test-hook elasticsearch.hook --restore                # its restore, as after an aborted attempt
sudo rebootctl test-hook elasticsearch.hook --restore --after-boot   # as after a reboot
```

It records nothing: a drain it runs stays in effect until you run its
restore. Run the restore before the next real run: that run's drain starts
over, and whatever the test drain left (a silence, a marker in
`$STATE_DIRECTORY`) is then only undone by its own expiry, if it has one. It does not run stop hooks, refuses a hook whose drain is pending a
real restore (run `rebootctl restore` instead), and refuses while a run or
a health check is in progress. A target member is named by its unit,
`rebootctl test-hook db-ok.service`.

### Ordering

Within a phase, hooks and target members run in the order their `After=` and
`Before=` give (a topological sort), ties by name. Units' own `After=` and
`Before=` between each other count too, and a hook may order itself against a
unit (`After=postgresql.service`). Edges to hooks of other phases are
ignored. A cycle, an `After=` naming nothing known, or any invalid hook file
makes the run end `blocked` before any hook runs.

## The contract

Exit **0** is success, **75** (`EX_TEMPFAIL`) a temporary failure, anything
else, or running into the timeout, a failure.

| Phase | 0 | 75 | other or timeout |
|---|---|---|---|
| precondition | pass | try again after `RetryIntervalSec` | `blocked` for this window |
| drain | drained | restore it, try again later | restore it, run `failed` |
| restore | restored | failure, retried until `HealthCheckSec` | failure, retried |
| health | healthy | failure, retried until `HealthCheckSec` | failure, retried |

Temporary failures are retried until the window's cutoff; then the run ends
`window_closed`.

**Reason.** Write one line to `$REBOOT_ORCHESTRATOR_REASON_FILE` to say why a
hook did not pass. It becomes the run's reason, as in
`drain elasticsearch.hook: cluster yellow`, in the journal, in `status` and in
the `reboot_orchestrator_last_outcome` metric. Without it the reason is
`<phase> <hook> exited <code>`, or that it was killed after its timeout. Keep
secrets out of it.

**Preconditions** must not change anything: `run --dry-run` runs them, with
`REBOOT_ORCHESTRATOR_DRY_RUN=1` set so a hook can skip side effects such as
notifications.
`rebootctl defer-while-active <glob>…` is a ready-made one that
exits 75 while a matching unit is active or activating:

```ini
[Hook]
Description=No backup is running
Phase=precondition
ExecStart=/usr/bin/rebootctl defer-while-active 'backup-*.service'
```

**Drains and their restore.** Once a drain starts, it is recorded in
`/var/lib/reboot-orchestrator/drained/`, and its restore will run. Restore is
one action for both cases where it is needed:

- after an aborted attempt, right away, for every drain that started (the
  failing one included), most recent first;
- after the reboot, early in boot, from `reboot-orchestrator-restore.service`,
  in reverse drain order. The record goes once the restore exits 0; a failing
  restore is retried.

`REBOOT_ORCHESTRATOR_RESTORE` tells the restore which case it is in:
`aborted` when the host has not rebooted since the drain, `after-boot` when
it has. It goes by the boot ID, so a `rebootctl restore` run by hand in the
same boot is `aborted`, and a host that crashed in the middle of a drain is
`after-boot`. `aborted` does not mean the services are up: if the stop
batch ran before the attempt was aborted, its units were started again just
before the restores run, and may still be coming up. Most restores do the
same in both cases, waiting for their service either way; one that should
not, say a silence that must outlast the services' start, can tell them
apart.

So a restore must:

- be idempotent, and safe after a drain that did nothing or failed halfway;
- wait for its own service to be up, since it may run before that service has
  started;
- leave the host as the drain found it. A drain that finds its service already
  drained (an operator drained the node by hand) records that in
  `$STATE_DIRECTORY`, and its restore leaves it drained.

[`contrib/examples/skeleton.sh`](../contrib/examples/skeleton.sh) and
[`skeleton.py`](../contrib/examples/skeleton.py) (standard library only) are
complete drain hooks that do all of this, to copy and fill in with your
service's commands.

**Stops.** All stop units, from stop hooks and from the stop target, are
stopped together in one systemd transaction, so systemd orders them by the
units' own `After=`, as at shutdown. An order that matters must therefore be
in the units already; shutdown needs it too. A unit killed after its
`TimeoutStopSec=` counts as stopped. If the stop fails, every unit it stopped
is started again, every drain is restored, and the run is `failed`.

**Health hooks** run after the boot, once no drain record is left. They are
retried until `HealthCheckSec`; the health check fails, and the host keeps its
fleet lock, if they never pass.

## Joining a phase with a unit

An ordinary service joins a phase by being wanted by its target:

| Target | What the runner does | The unit must be |
|---|---|---|
| `reboot-orchestrator-precondition.target` | Starts it and reads its exit status, as for a precondition hook | `Type=oneshot` without `RemainAfterExit=yes` |
| `reboot-orchestrator-stop.target` | Stops it with the stop batch | any type |
| `reboot-orchestrator-health.target` | Starts it after the boot; success is `Result=success` | `Type=oneshot` without `RemainAfterExit=yes` |

Add the unit with `[Install] WantedBy=reboot-orchestrator-health.target` and
`systemctl enable`, or with a `Wants=` drop-in on the target. The targets
themselves are never started; the runner only reads what they want. A
precondition or health member that is not `Type=oneshot`, or has
`RemainAfterExit=yes`, makes the run `blocked`.

A member's own `Description=` is shown where a hook's would be, the phase's
timeout ceiling applies (the runner stops a unit that overruns), and it gives a
reason by writing `/run/reboot-orchestrator/reason/<unit>`. Precondition and
health units that fail are reset once read, so they do not trip the
failed-units check.
