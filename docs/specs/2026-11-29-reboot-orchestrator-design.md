# reboot-orchestrator — design

**Status:** Draft 2026-11-29; contrib, releases, the VM test and docs
(§7.9–7.12) amended 2026-11-30; the `rebootctl` command, `test-hook`, the
restore context, five more contrib packages and the Pages layout amended
2026-11-30; the docs site, its cookbook and the Pages workflow (§7.10,
§7.12) amended 2026-12-01.
**Origin:** extracted from a production fleet's in-house reboot tooling
(Matchory's `safe_reboot` Puppet module, in the private `matchory/platform`
repo), which has rebooted that fleet nightly since October 2026.

## 1. Why

The problem has answers only for specific
platforms (§4): kured for Kubernetes nodes, Zincati with FleetLock for
image-based Fedora CoreOS and Flatcar, Cluster-Aware Updating for Windows
failover clusters, ProxPatch for Proxmox. On plain systemd hosts, VMs and
bare metal running stateful services, there is unattended-upgrades'
`Automatic-Reboot` (asks no service first) and the archived
alphagov/puppet-unattended_reboot (check scripts and an etcd lock, no
restore or health check after boot). Nothing does the whole lifecycle:
precondition checks, drain with restore, ordered stop, reboot, restore,
health check, inside a maintenance window, failing closed, with metrics that
prove the host came back healthy.

The pitch: **kured for systemd hosts.** Released as open source; the fleet
it comes from moves onto the released package, not a fork.

## 2. Goals, non-goals, anti-goals

Goals:
- A standalone tool any systemd host can install from a package, with no
  Puppet, Docker or Matchory assumptions in the core.
- A frozen, versioned hook contract service owners can write against in any
  language and ship in their own packages.
- systemd-native: unit-file syntax, systemd's search paths, drop-ins,
  masking, journald, inhibitors, and targets through which ordinary systemd
  services join the precondition, stop and health phases.
- Fleet coordination without a server of our own: a FleetLock client.
- Established terminology throughout (§3).
- The original fleet can move onto the package without losing any of the
  protection its in-house version gives today.

Non-goals:
- Installing updates (unattended-upgrades, dnf-automatic do that).
- Kubernetes nodes (kured) and image-based OSes (Zincati).
- Non-systemd init systems.
- RHEL-family packages in v1. Nothing may preclude it: the reboot sentinel
  is configurable, including a command (§5.2).
- A daemon, a native Prometheus endpoint, a UI, notifications, or a lock
  server of our own.

Anti-goals (failure even if it works):
- Installing or upgrading the package reboots a host. Nothing happens until
  an operator enables the timer.
- Any missing, unreadable or invalid input leads to a reboot. Every gate
  fails closed; only a positive, complete pass reboots.
- Matchory names, labels or hostnames anywhere in the project.
- A hook author has to read the runner's source to know what happens on
  failure.
- Home-grown words where the field has a name.

## 3. Terminology

Every term below is used with this meaning in code, config, metrics and
docs. Where the field has an established name, we use it.

| Term | Meaning | Established in |
|---|---|---|
| reboot required, reboot sentinel | A pending reboot, signalled by a file or command | Debian `/run/reboot-required`; kured `--reboot-sentinel` |
| maintenance window | Recurring time span in which reboots may start | Zincati, AWS SSM, Landscape |
| enabled | `reboot-orchestrator.timer` is enabled and active: this host reboots itself | systemd |
| paused | Operator hold on an enabled host, with a reason, until unpaused | kured manual lock, CAU `SuspendNode` |
| inhibitor | systemd/logind lock that blocks shutdown | systemd |
| precondition | Check that must pass before anything changes | kured "blocking" checks, CAU `PreUpdateScript` |
| drain | Move work and traffic off the host before stopping it | Kubernetes, Nomad, load balancers |
| restore | Undo a drain: after an aborted attempt, and after the reboot | kured uncordons in both cases |
| stop | Stop units explicitly before the reboot | systemd |
| pre-reboot delay | Hold after the drains so monitoring sees the reboot coming | Ansible `pre_reboot_delay`, kured `--reboot-delay` |
| health check | Post-boot verification the host's services are healthy | Ansible `test_command`, CAU reboot timeout |
| fleet lock, group | FleetLock reboot lock and lock group (slots live in the server) | FleetLock, airlock |
| lock release delay | Hold the fleet lock a while after the health check passes | kured `--lock-release-delay` |
| hook | A unit of work in one phase | git hooks |
| dry run | Evaluate without changing anything | standard |
| `EX_TEMPFAIL` (75) | Temporary failure: try again later | sysexits(3) |

Renamed from the in-house version: kill switch/arm/disarm → the timer's
systemd state + paused; check →
precondition; undo and resume → restore; decline → blocked; announce →
pre-reboot delay; postcheck → health check; tier → config.

## 4. Prior art, and what we take from it

| Tool | Scope | Taken |
|---|---|---|
| kured | Kubernetes nodes | One restore action for abort and post-boot (it uncordons in both); don't restore what was already drained before (it records `Unschedulable`); reboot sentinel command; lock release delay; Prometheus-alert precondition (contrib), including its warning to filter out the reboot alert itself |
| Zincati + FleetLock, airlock | Image-based OSes | FleetLock client; app-specific machine id as node id; maintenance windows as days + start + length, crossing midnight, with its DST caveats; logged-in-user grace (contrib) |
| locksmith | CoreOS (deprecated) | Confirms the move from a built-in etcd lock to a lock protocol |
| Windows CAU | Failover clusters | Pre/post scripts mapping to precondition/health; reboot timeout counts as failure; fleet circuit breaker (`MaxFailedNodes`) → a lock kept on failure; a recovery command for stuck state (`ForceRecovery`); per-run report |
| AWS SSM maintenance windows | Cloud patching | Cutoff: stop starting new work when too little window remains |
| Ansible `reboot` | Ad-hoc | Prove the reboot happened by comparing `boot_id` |
| needrestart, `dnf needs-restarting -r` | Detection | Sentinel command, failing closed (dnf exits 1 for "needed" and for errors) |
| alphagov/puppet-unattended_reboot | Puppet + etcd | Confirms the shape; shows the gap (no restore or health check) |

Not taken for v1: soft-reboot and kexec as reboot methods (systemd ≥ 254;
soft-reboot does not apply a new kernel or microcode, the main cause of a
required reboot); notifications (a drain hook can notify).

## 5. Constraints

- Linux with systemd ≥ 252 (Debian 12). Targets in v1: Debian 12/13, Ubuntu
  24.04/26.04, amd64 and arm64.
- Go, one static binary. D-Bus to systemd and logind
  (`github.com/coreos/go-systemd/v22`; its unit-file parser handles syntax,
  the search-path and drop-in merging is ours).
- Runs as root.
- No network access in the core except the FleetLock client.
- Config keys, the hook contract, the command name and its subcommands, unit
  and target names and metric names are public API from 1.0 (semantic
  versioning).
- License MIT, copyright Matchory GmbH, repo `matchory/reboot-orchestrator`.

## 6. Approaches

- **A. Hooks are real systemd units.** Each phase a target, hooks oneshot
  services attached to it. Rejected as the main model: systemd's pass/fail
  can't express "try again later" (75); a drain's restore can't be
  `ExecStop`, because shutdown stops every unit and would restore mid-reboot;
  sequential abort-on-first-failure would rely on hook authors adding
  `Requires=` between each other. systemd has no custom unit types, and a
  generator turning hooks into units adds visibility only.
- **B. systemd-style `.hook` files, run by our runner. (picked)** Unit-file
  syntax, systemd search paths, drop-ins, masking; each hook runs as a
  transient systemd unit; the runner owns retry, restore and ordering.
- **C. kernel-install-style directories of executables.** Least work, could
  stay bash, but per-hook settings would be encoded in file names.

Picked: **B, plus targets** (§7.6) for the phases where systemd's model fits
(precondition, stop, health). Drain stays `.hook`-only. Go from the start.

Contrib (§7.9) ships as **one package per integration, active on install**,
the Debian norm. Rejected: one package with every hook off until an operator
links it in (a second step for every user), one package with every hook on
(installing it for one integration silently adds the others, e.g. delaying
reboots for logged-in users), and example files only (every host copies
scripts by hand). An apt collector of our own was dropped for the upstream
one.

The apt repository (§7.10) lives on **GitHub Pages**, beside the Releases
that hold the same packages. Rejected: Cloudflare R2 behind our own domain
(a bucket, a token and DNS for a project meant to stand alone) and a hosted
service such as Cloudsmith (a third party holding the signing key between us
and our hosts).

## 7. Design

### 7.1 What ships

| File | Purpose |
|---|---|
| `/usr/bin/rebootctl` | The binary, all subcommands (§7.8) |
| `reboot-orchestrator.service` | Oneshot `rebootctl run` |
| `reboot-orchestrator.timer` | Fires at each maintenance window start; `OnCalendar=`/`RandomizedDelaySec=` come from the generator |
| `/usr/lib/systemd/system-generators/reboot-orchestrator-generator` | Writes the timer drop-in from the config (§7.2) |
| `reboot-orchestrator-restore.service` | `Type=exec` `rebootctl restore` after `network-online.target`, not waiting for `multi-user.target` and not holding up boot while restores run; `Restart=on-failure`, `RestartSec=5min` |
| `reboot-orchestrator-health-check.service` | `Type=exec` `rebootctl health-check` after `multi-user.target` and the restore service, not holding up boot; `RemainAfterExit=yes`, `Restart=on-failure`, `RestartSec=5min`. It may start while restores still run and retries until they are done (§7.4) |
| `reboot-orchestrator-metrics.{service,timer}` | Hourly `rebootctl metrics`; no-op when metrics are off |
| `reboot-orchestrator-{precondition,stop,health}.target` | §7.6; `RefuseManualStart=yes` |
| `/etc/reboot-orchestrator/reboot-orchestrator.conf` | Commented defaults, like `journald.conf` |
| `/usr/lib/reboot-orchestrator/hooks/` | Vendor hooks (empty in the core package) |

**Names.** The command is `rebootctl`, as `systemctl` is to systemd; the
project, the packages, the units, the directories, the environment variables
and the metrics keep the name `reboot-orchestrator`. The generator is the
same binary under the name `reboot-orchestrator-generator`.

Units live in `/usr/lib/systemd/system/`. The package enables the restore,
health-check and metrics units, never the timer.
State lives in `/var/lib/reboot-orchestrator` (`StateDirectory=` on every
service), runtime files in `/run/reboot-orchestrator` (`RuntimeDirectory=`
with `RuntimeDirectoryPreserve=yes` on the run, restore and health-check
services: it also holds operator hooks and drop-ins, so it is never removed).

**Enabling and pausing.** There is no separate arming switch: a host
reboots itself once `systemctl enable --now reboot-orchestrator.timer` has
been run, and not before. A host that should never reboot itself leaves the
timer disabled and still gets metrics, restore and health checks.
`rebootctl pause --reason <text>` is a temporary operator hold on
an enabled host: a state file outside config management's reach (which would
otherwise re-enable a disabled timer), kept until `unpause`. A paused `run`
ends with outcome `paused`.

### 7.2 Configuration

Read the way systemd reads `journald.conf`: built-in defaults, then
`/etc/reboot-orchestrator/reboot-orchestrator.conf`, then drop-ins `*.conf`
from `/etc/reboot-orchestrator/reboot-orchestrator.conf.d/`,
`/run/reboot-orchestrator/reboot-orchestrator.conf.d/` and
`/usr/lib/reboot-orchestrator/reboot-orchestrator.conf.d/`, sorted by file
name across all three, a same-named file in an earlier directory hiding
later ones (systemd's order, unlike Zincati's, where `/run` wins). Later
assignments win; an empty assignment resets a list, or a single-value key to
its default. Unknown keys, unparsable values, `TimeZone=Local` and a
retry interval or timeout that is not positive are an error: `run` reports outcome `failed` with the
reason, `verify` reports.

```ini
[Reboot]
# Repeatable: [weekdays] HH:MM <duration>. May cross midnight. Weekdays as
# in systemd.time(7) (Mon..Fri, Sat,Sun).
MaintenanceWindow=01:00 3h
# IANA name. Default UTC. A window's start is wall-clock time in this zone,
# its length absolute; on a DST change day the start shifts with the clock.
TimeZone=UTC
# Default: the shortest window minus CutoffSec minus [Timeouts]
# PreconditionSec, at least 0, so a delayed start still leaves room for the
# preconditions (they run before the window gate) and the drains.
RandomizedDelaySec=
# Retry interval after a temporary failure (75), until the cutoff.
RetryIntervalSec=5min
# Drains start only if at least this much window remains. Default:
# [Timeouts] DrainSec + PreRebootDelaySec.
CutoffSec=
PreRebootDelaySec=40s
# Phases that must have at least one hook, else blocked.
RequireHooks=

[RebootSentinel]
# Repeatable. Any existing path means a reboot is required.
Path=/run/reboot-required
# Optional; runs if no path exists. Exit 0: required. Exit 1: not required.
# Anything else: error (outcome failed, no reboot).
Command=

[Timeouts]
# Ceilings per hook run; a hook's TimeoutSec= may only shorten them.
PreconditionSec=5min
DrainSec=30min
HealthSec=1min
# How long restore and health-check keep retrying before failing.
HealthCheckSec=10min

[HealthCheck]
# Any failed service fails the health check.
FailOnFailedUnits=yes

[FleetLock]
# Empty: no fleet lock.
URL=
Group=default
LockReleaseDelaySec=0

[Metrics]
# node_exporter textfile directory. Empty: no metrics files.
TextfileDirectory=
```

**Maintenance windows and the timer.** The generator turns each
`MaintenanceWindow=` into an `OnCalendar=` line at its start (weekdays,
`TimeZone`) and sets `RandomizedDelaySec=` and `AccuracySec=1s`, in a drop-in for
`reboot-orchestrator.timer`. Config changes take effect on
`systemctl daemon-reload`, like `/etc/fstab`. If the config is invalid, the
generator falls back to a daily trigger at 00:00 UTC so `run` starts and
reports the error, instead of the timer silently failing to load. A run binds
to the window its start falls in (fixed once per run); a run outside every
window ends `blocked`, unless `--ignore-maintenance-window`. `Persistent=`
stays off: a host powered off through its window waits for the next one.

### 7.3 Hook files

**Locations,** highest priority first: `/etc/reboot-orchestrator/hooks/`,
`/run/reboot-orchestrator/hooks/`, `/usr/local/lib/reboot-orchestrator/hooks/`,
`/usr/lib/reboot-orchestrator/hooks/`. A file name hides the same name in
lower directories. `x.hook` takes drop-ins from `x.hook.d/*.conf` in every
location, in file-name order. A symlink to `/dev/null` or an empty file masks
the hook. Names match `[a-z0-9@._-]+\.hook`.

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
EnvironmentFile=/etc/es-reboot/env
```

| Key | Phases | Meaning |
|---|---|---|
| `Description=` | all | Shown in logs and `run --dry-run` |
| `Phase=` | — | `precondition`, `drain`, `stop` or `health`. Required |
| `ExecStart=` | precondition, drain, health | Required there |
| `ExecRestore=` | drain | Required. Undoes the drain (§7.4) |
| `Unit=` | stop | Required there; the only other keys are `Description=` and `Condition*` |
| `TimeoutSec=` | not stop | Shortens the phase ceiling; longer is an error |
| `After=`, `Before=` | not stop | Hook names (`x.hook`) or unit names (§7.6); edges into other phases are ignored |
| `ConditionPathExists=` | all | `!` negates; repeatable; false skips the hook, it doesn't fail it |
| `EnvironmentFile=`, `User=`, `Group=` | not stop | Passed to the transient unit |

Commands use systemd's command-line quoting, no shell, no specifiers; a hook
wanting a shell writes `/bin/sh -c '…'`.

**Execution.** Each command runs as a transient oneshot service
`reboot-orchestrator-<phase>-<action>-<escaped hook>.service` (action `start`
or `restore`; the hook name without `.hook`, escaped as `systemd-escape`
does, so distinct hooks never share a unit) with `TimeoutStartSec=` set to the
effective timeout (a timeout kills the whole cgroup),
`CollectMode=inactive-or-failed` (no failed units left behind), output in the
journal under that unit, and `StateDirectory=reboot-orchestrator/hooks/<hook>`
so the hook gets a `$STATE_DIRECTORY` that survives the reboot. Environment
also carries `REBOOT_ORCHESTRATOR_PHASE`, `REBOOT_ORCHESTRATOR_ACTION`
(`start` or `restore`), `REBOOT_ORCHESTRATOR_REASON_FILE`, and in a dry run
`REBOOT_ORCHESTRATOR_DRY_RUN=1` (unset otherwise).

**Ordering** within a phase: topological sort over `After=`/`Before=`, ties
by name in byte order. A cycle, an `After=` naming nothing known, or any
invalid file ends the run `blocked` before anything runs.

### 7.4 The contract (frozen at 1.0)

Exit codes: **0** success, **75** (`EX_TEMPFAIL`) temporary failure, anything
else or a timeout is a failure.

| Phase | 0 | 75 | other / timeout |
|---|---|---|---|
| precondition | pass | try again after `RetryIntervalSec` | `blocked` for this window |
| drain | drained | restore, try again later | restore, `failed` |
| restore | restored | failure (retried until `HealthCheckSec`) | failure (retried) |
| health | healthy | failure (retried every 15s until `HealthCheckSec`) | failure (retried) |

- **Reason:** the first line written to `$REBOOT_ORCHESTRATOR_REASON_FILE`
  becomes the run's reason (`drain elasticsearch.hook: cluster yellow`);
  without one, `<phase> <hook> exited <rc>` or `killed after <n>s`.
- **Preconditions** must not change state; `run --dry-run` runs them. In a
  dry run `REBOOT_ORCHESTRATOR_DRY_RUN=1` is set so a hook can skip side
  effects like notifications.
- **Restore context:** a restore gets `REBOOT_ORCHESTRATOR_RESTORE=aborted`
  when the host has not rebooted since its drain, and `after-boot` when it
  has. The drain record keeps the boot ID the drain ran in; the runner
  compares it with the current one, so a manual `rebootctl restore` in the
  same boot is `aborted` too, and a host that crashed mid-drain is
  `after-boot`. `aborted` does not mean the services are up: units the stop
  batch stopped are started again just before the restores and may still be
  starting, so a restore waits for its service in both cases. A hook that
  needs no difference ignores it.
- **Restore** is one idempotent action for both cases. After an aborted
  attempt it runs for every drain that started, the failing one included,
  most recent first, right away. After a reboot it runs from
  `reboot-orchestrator-restore.service` early in boot, in reverse drain
  order, for drains recorded in `/var/lib/reboot-orchestrator/drained/`; the
  record goes once restore exits 0, and a failing restore is retried, then
  the unit's `Restart=` tries again. `restore` refuses while a run is in
  progress (that run restores its own drains), but not while a health check
  runs, which waits for it. `run`, `release-lock` and `forget-drain` take
  the run lock (`/run/reboot-orchestrator/run.lock`) exclusively, the health
  check shared, and `restore` only probes it shared; none waits for it. Two
  health checks may therefore overlap; each only records its success and
  releases the fleet lock, so a clash can at worst fail one of them, which
  keeps the lock. A drain's `User=`/`Group=` are resolved before its record
  is written, so a bad user leaves no record.
  A restore must be safe after a drain that took nothing, must wait for its
  own service itself, and must leave the host as the drain found it: a hook
  that finds its service already drained (say an operator drained the node)
  records that in `$STATE_DIRECTORY` and its restore leaves it drained.
- **Stop:** all stop units (`.hook` and target, §7.6) are stopped as one
  batch in a single systemd transaction (separate `StopUnit` calls are not
  ordered against each other; e.g. one transient unit that `Conflicts=`
  every stop unit), so systemd orders the stops by the units' own `After=`,
  as at shutdown. A stop that runs into `TimeoutStopSec` and is killed
  counts as stopped. If the batch fails, every unit it stopped is started
  again, every drain is restored, and the run is `failed`. The wait for those
  starts is bounded by `DrainSec`: a unit not back by then counts as not
  started again, and the restores still run. An order that
  matters must be in the units already, because shutdown needs it too.
- **Abort and the fleet lock:** after an aborted attempt (steps 8–11) the
  fleet lock is released only when the host is back as the run found it:
  every restore exited 0, no drain record remains, and every unit started
  again is active. Otherwise the lock stays held, as after a failed health
  check, and the journal says why.

**Run sequence** (`rebootctl run`):

1. Not paused, else `paused`. (A disabled timer never starts `run`; a manual
   `run` on such a host proceeds, as any manual start of a unit does.)
2. Config valid, else `failed`.
3. Reboot sentinel says required, else `not_required`.
4. Every hook valid, ordering resolvable, `RequireHooks` met, else `blocked`.
5. No shutdown inhibitor held in mode `block` or `block-weak` (logind
   `ListInhibitors`), else temporary failure. systemd ≥ 257 makes `block`
   bind root and adds `block-weak`; older logind lets root past `block`. We
   honour both on every version. Any workload, or a login session through
   `pam_systemd inhibit=` (systemd ≥ 262), can hold the host up this way.
6. Precondition hooks and units.
7. Inside the maintenance window with at least `CutoffSec` left (skipped by
   `--ignore-maintenance-window`), else `blocked`. Last gate before anything
   changes.
8. Fleet lock (§7.5), then drain hooks.
9. Write the announce metric, hold `PreRebootDelaySec`.
10. Stop batch.
11. Check inhibitors again, record `boot_id` and the reboot timestamp, then
    logind `Reboot`. If an inhibitor appeared or logind refuses: start the
    stopped units (the wait bounded by `DrainSec`, as after a failed stop
    batch), restore, `failed`. A `Reboot` call that returns an error counts
    as a refusal only once the host is known not to be shutting down (logind
    `PreparingForShutdown` false and systemd `SystemState` not `stopping`,
    read within 30s). If it is shutting down, the run ends `rebooting`
    ("rebooting (reboot call returned: …)") and keeps the reboot and drain
    records and the fleet lock. If that state cannot be read in time, the
    same is kept and no unit is started again, but the run is `failed`,
    naming both errors; it counts as an unsuccessful run even if the reboot
    then completes. Either way, if the host stays up after all, nothing
    undoes the attempt: the stop units stay stopped, the drains stay in
    place, the fleet lock stays held (the health check runs only at boot),
    every later run ends `blocked` ("restore pending: …", or "fleet lock
    still held" once the records are gone) and
    `reboot_orchestrator_consecutive_unsuccessful_runs` climbs. To recover,
    reboot by hand, which lets restore and the health check finish as after
    any reboot; or run `restore`, start the stop units again and
    `release-lock`.

A temporary failure in steps 5–8 retries from step 1 every
`RetryIntervalSec` until the cutoff, then ends `window_closed`; in a run
outside every window (without `--ignore-maintenance-window`) it ends
`blocked`, "outside the maintenance window", at once. Outcomes
other than `failed` are expected: `run` exits 0 for them, non-zero for
`failed`, so the unit fails only on real failures. Each run logs one
structured journal entry with `REBOOT_ORCHESTRATOR_OUTCOME=` and
`REBOOT_ORCHESTRATOR_REASON=` fields: the per-run report. The outcome,
reason and time are also kept in the state, where `status` reads them.

**Health check** (`rebootctl health-check`), after boot:
1. Fail if `boot_id` equals the recorded one (the reboot did not happen),
   whatever the timestamps say; with none recorded, fail only if a reboot
   was started after the last successful health check.
2. Retried every 15s until `HealthCheckSec`, each attempt ending at its
   first failure: no drain record may remain (a restore still pending fails
   the attempt, not the check: the health check may start while the restore
   service still runs); no failed unit if `FailOnFailedUnits=yes` (except
   our own transient units); then the health hooks and units.
3. Wait up to 2 min for NTP sync before stamping the success time, as today.
4. On success: hold `LockReleaseDelaySec`, then release the fleet lock.
On failure the fleet lock stays held: with a lock group of N slots, N hosts
failing their health check stop the fleet's reboots until someone looks (the
circuit breaker, as CAU's `MaxFailedNodes`).

### 7.5 FleetLock

Client of the FleetLock protocol: `POST <URL>/v1/pre-reboot` before the
drains, `POST <URL>/v1/steady-state` from the health check, header
`fleet-lock-protocol: true`, body
`{"client_params":{"id":"<node id>","group":"<Group>"}}`. HTTP 200 is
success. **Every other status is a temporary failure (75):** the protocol
can't tell a busy lock from a server error (airlock answers HTTP 500 for
both), so the error's `kind` goes into the reason, not the outcome. Node id:
the app-specific machine id, as Zincati derives it. We release only after
the health check, not at boot as Zincati does. `Group` must match
`^[a-zA-Z0-9.-]+$`.

### 7.6 Targets

Ordinary services join a phase by being wanted by its target, through
`[Install] WantedBy=` and `systemctl enable`, or a `Wants=` drop-in on the
target. The targets are never started; the runner reads their `Wants`.

| Target | Runner behaviour | Unit requirement |
|---|---|---|
| `reboot-orchestrator-precondition.target` | Starts each unit, reads `ExecMainStatus`; same table as precondition hooks | `Type=oneshot` |
| `reboot-orchestrator-stop.target` | Its units join the stop batch | none |
| `reboot-orchestrator-health.target` | The health check starts each unit; success = `Result=success` | `Type=oneshot` |

The phase ceiling applies (the runner stops a unit that overruns). A
member's own `Description=` is shown where a hook's would be. A unit
can give a reason by writing `/run/reboot-orchestrator/reason/<unit>`.
Precondition and health units that fail are reset (`ResetFailedUnit`) once
read, so they don't trip failed-unit checks. Units share the phase's
ordering with `.hook` files: a `.hook` may say `After=postgresql.service`,
and units' own `After=`/`Before=` between each other count. A member that
isn't `Type=oneshot` where required makes the run `blocked`.

No drain target: a drain needs a restore, and a unit has no clean place for
one.

### 7.7 Metrics

Written atomically into `TextfileDirectory`; skipped when it is empty or
missing.

| Metric | Meaning |
|---|---|
| `reboot_orchestrator_enabled` | Timer enabled and active (0/1) |
| `reboot_orchestrator_paused` | Paused (0/1) |
| `reboot_orchestrator_reboot_required` | Sentinel says required (0/1) |
| `reboot_orchestrator_reboot_required_since_timestamp_seconds` | First sighting, kept across rewrites of the flag file |
| `reboot_orchestrator_last_run_timestamp_seconds` | Last run |
| `reboot_orchestrator_last_outcome{outcome,reason}` | `rebooting`, `not_required`, `paused`, `blocked`, `window_closed`, `announced`, `failed` |
| `reboot_orchestrator_consecutive_unsuccessful_runs` | Runs in a row that ended `blocked` or `failed` with a reboot required |
| `reboot_orchestrator_announced_timestamp_seconds` | Last announce (step 9) |
| `reboot_orchestrator_last_reboot_timestamp_seconds` | Last reboot started |
| `reboot_orchestrator_health_check_success` | Last health check (0/1) |
| `reboot_orchestrator_last_health_check_success_timestamp_seconds` | Last successful health check |

`run`, `health-check` and the hourly `metrics` write them, into
`reboot-orchestrator-run.prom`, `reboot-orchestrator-health-check.prom` and
`reboot-orchestrator-status.prom`. Generic alert rules: §7.9.

### 7.8 Commands

| Command | Does |
|---|---|
| `run [--dry-run] [--ignore-maintenance-window]` | §7.4. `--dry-run` runs steps 1–7, preconditions included, prints the resolved hooks per phase with their `Description=` (`  x.hook — Drain this Elasticsearch node`; a target member's is the unit's own), the hooks a false condition skips (`skipped: x.hook (ConditionPathExists=…)`), and "would reboot" or the reason; changes nothing |
| `restore` | Pending restores after boot; refuses (exit 1, "run or health check in progress") while a run holds the run lock, not while a health check does (§7.4) |
| `health-check` | §7.4 |
| `status` | Timer state, paused, sentinel, window, pending restores, last outcome (from the state), fleet lock held |
| `pause --reason <text>`, `unpause` | Operator hold |
| `release-lock [--forget]` | Releases the fleet lock by hand (the circuit-breaker reset). `--forget` only clears the local lock record, without contacting a server, and warns that a server-side lock, if any, stays held. Refuses while a run or health check is in progress |
| `forget-drain <hook>`, `forget-drain --all` | Removes drain records without running their restore, with a warning: for a restore that can never succeed. Refuses while a run or health check is in progress |
| `verify [path…]` | Lints config and hooks, like `systemd-analyze verify` |
| `cat <hook>` | The merged hook with drop-ins, like `systemctl cat` |
| `metrics` | Writes the periodic metrics |
| `defer-while-active <glob>…` | Precondition helper: 75 while a matching unit is active or activating |
| `test-hook <hook> [--restore [--after-boot]]` | Runs one hook's `ExecStart=` (or, with `--restore`, its `ExecRestore=` with `REBOOT_ORCHESTRATOR_RESTORE=aborted`, or `after-boot`) exactly as a run would: merged with its drop-ins, its conditions checked (a false one prints the skip and exits 0), as the same transient unit with the same environment, `$STATE_DIRECTORY` and timeout. Prints the result (`pass`, `temporary failure: <reason>` or `failure: <reason>`, a timeout's reason being `… killed after <n>s`) and exits 0, 75 or 1 to match. Also takes a precondition or health target member by unit name. Writes no drain record and no outcome; a drain it runs stays in effect until its restore is run, and the command says so, also after a drain that did not pass. Refuses stop hooks, and `--restore` for anything but a drain; refuses a hook with a drain record, pointing at `restore` (so it never stands in for a real restore, and never runs the same transient unit as the restore service); takes the run lock as `release-lock` does, so it refuses while a run or health check is in progress |

### 7.9 Contrib, in the same repo

**Packages.** Each integration is its own `.deb`, built by the same
goreleaser config and released with the core, depending on
`reboot-orchestrator` (unversioned: every package ships from the same tag, and
a contrib hook that comes to need a newer core states `>=` that version). As with any Debian package,
installing it turns it on: it ships its hooks (one, except `-rabbitmq`) in
`/usr/lib/reboot-orchestrator/hooks/`, and installing
`reboot-orchestrator-docker` is the decision to gate reboots on Docker.
Masking the hook (§7.3) or removing the package turns it off. A package
without a usable default skips its hook (`ConditionPathExists=`) until it is
configured.

Each package ships one Go helper, `/usr/libexec/reboot-orchestrator/<name>`,
a separate `main` under `contrib/<name>/` in this module (so the core's
dependency limit, go-systemd and godbus, holds for contrib too). Helpers
follow the hook contract (§7.4): exit 0, 75 or 1, the reason's first line in
`$REBOOT_ORCHESTRATOR_REASON_FILE`. Settings come from environment variables
in `/etc/reboot-orchestrator/contrib/<name>.env`, read through the hook's
`EnvironmentFile=` (optional, `-` prefix, unless noted). A setting that does
not parse makes the helper exit 1. The package ships no `.env` file; the
variables are documented in `docs/reference/packages/` and the helper's `--help`.

| Package | Hook | Behaviour |
|---|---|---|
| `reboot-orchestrator-puppet` | `puppet.hook`, precondition | 75 while `agent_catalog_run.lock` exists (checked first, in `/opt/puppetlabs/puppet/cache/state/` and `/var/cache/puppet/state/`). Then reads the first existing `last_run_summary.yaml` of `/opt/puppetlabs/puppet/public/`, `/opt/puppetlabs/puppet/cache/state/`, `/var/cache/puppet/public/`, `/var/cache/puppet/state/`. 1 if none exists, it does not parse, its `last_run` is older than `PUPPET_MAX_AGE` (systemd time span, default `2h`), or `resources.failed`, `resources.failed_to_restart` or `events.failure` is above 0 |
| `reboot-orchestrator-docker` | `docker.hook`, precondition | Exit 0 if no `dockerd` binary exists (`/usr/bin/dockerd`, `/usr/sbin/dockerd`): no Docker, no containers to protect, as in-house. Otherwise lists running containers through the Engine API on `/run/docker.sock` (no `docker` CLI), filtered by `DOCKER_BLOCK_LABEL` (`key` or `key=value`, default `reboot-orchestrator.block=true`). Any match: 1, the reason naming the containers. A missing socket, an API error or no answer within 60s: 1 |
| `reboot-orchestrator-prometheus` | `prometheus-alerts.hook`, precondition, `ConditionPathExists=/etc/reboot-orchestrator/contrib/prometheus-alerts.env` (required there) | Runs the instant query `ALERTS{alertstate="firing",<PROMETHEUS_ALERT_SELECTOR>,alertname!~"<PROMETHEUS_ALERT_IGNORE>"}` against `PROMETHEUS_URL` (required; any Prometheus-compatible query API; userinfo in the URL is sent as basic auth). `PROMETHEUS_ALERT_SELECTOR` is required too, one or more label matchers (`instance=~"%H.*"`); unset or empty exits 1, since matching every alert in the fleet would hold every host. `%H` in the selector expands to the host name. `PROMETHEUS_ALERT_IGNORE` defaults to `RebootOrchestrator.*`. Any series: 75, the reason naming the alerts. Query error, non-200 or no answer within 30s: 1 |
| `reboot-orchestrator-dpkg` | `dpkg.hook`, precondition, `ConditionPathExists=/var/lib/dpkg/status` | 75 while a process holds `/var/lib/dpkg/lock-frontend` or `/var/lib/dpkg/lock` (tested with `F_GETLK`, which takes nothing, so an apt run starting meanwhile never fails on our account) or `apt-daily-upgrade.service` is active or activating. Then 1 if dpkg was left unfinished: a file in `/var/lib/dpkg/updates/`, or a package in `/var/lib/dpkg/status` whose state is not `installed`, `not-installed` or `config-files` (half-installed, unpacked, half-configured, triggers pending or awaited; a pending `update-initramfs` trigger is how a kernel update fails to boot), the reason naming up to three packages |
| `reboot-orchestrator-storage` | `storage.hook`, precondition | md: for each `/sys/block/md*/md/`, 75 while `sync_action` is `resync`, `recover` or `reshape`; 1 if `degraded` is above 0 and the array is not recovering. `check` and `repair` pass: they resume after the reboot. ZFS, if `zpool` exists: `zpool status` (bounded at 60s, past which 1); 75 while a pool resilvers; 1 for a pool not `ONLINE` and not resilvering. A scrub passes: it resumes after the reboot. A host with neither passes. The reason names the array or pool and its state |
| `reboot-orchestrator-alertmanager-silence` | `alertmanager-silence.hook`, drain, `ConditionPathExists=/etc/reboot-orchestrator/contrib/alertmanager-silence.env` (required there) | Drain: creates a silence through Alertmanager's v2 API at `ALERTMANAGER_URL` (required; userinfo is sent as basic auth) for `ALERTMANAGER_MATCHERS` (required; label matchers as in PromQL, separated by commas, `instance=~"%H(:[0-9]+)?",job="node"`; `%H` expands to the host name, regex-quoted in `=~` and `!~` matchers; unset or empty exits 1, since an empty matcher list would silence the fleet), ending after `ALERTMANAGER_SILENCE_DURATION` (systemd time span, default `2h`), so a host that never returns is not silenced for good. The silence ID goes into `$STATE_DIRECTORY`. Restore: with `REBOOT_ORCHESTRATOR_RESTORE=aborted`, expires the silence; with `after-boot`, moves its end to `ALERTMANAGER_SILENCE_GRACE` (default `15m`) from now, since the restore runs before the host's services are back. It never moves the end later than it was. No ID, a silence that is gone or already expired: 0. Unreachable, non-2xx or no answer within 30s: 1. Its name sorts first among the shipped drains, so it drains first and restores last |
| `reboot-orchestrator-rabbitmq` | `rabbitmq.hook`, precondition, and `rabbitmq-drain.hook`, drain; both `ConditionPathExists=/usr/sbin/rabbitmq-upgrade` and `ConditionPathExists=/etc/systemd/system/multi-user.target.wants/rabbitmq-server.service` (installed and enabled) | Precondition: 1 unless `rabbitmq-diagnostics check_running` passes (the CLI documents only zero and non-zero exits, so a node that does not answer cannot be told from a critical one); then 75 while `rabbitmq-queues check_if_node_is_quorum_critical` exits non-zero (its quorum queues would lose their majority), the reason naming the queues. Maintenance mode is read from `rabbitmq-diagnostics status --formatter json` (`is_under_maintenance`; absent: 1). Drain: if the node is already in maintenance mode, records that in `$STATE_DIRECTORY` and passes; otherwise `rabbitmq-upgrade drain`. Restore: waits for `check_running` (`RABBITMQ_START_TIMEOUT`, default `5m`), then `rabbitmq-upgrade revive` only if the node is in maintenance and the drain did not find it there (a restart ends maintenance by itself). For RabbitMQ installed on the host; a broker in a container is drained by whatever schedules the container |
| `reboot-orchestrator-elasticsearch` | `elasticsearch.hook`, drain, `ConditionPathExists=/etc/reboot-orchestrator/contrib/elasticsearch.env` (required there) | The former example's behaviour, settings and test cases, in Go: drain checks the cluster is green (and, unless `REQUIRE_REPLICAS=0`, that every index has a replica), else 75; a transient `cluster.routing.allocation.enable=all`, which would override the persistent restriction, exits 1; if allocation is unrestricted, or a marker in its `$STATE_DIRECTORY` says this hook restricted it, writes the marker and sets `cluster.routing.allocation.enable=primaries`, leaving a restriction the operator made alone; then flushes. Restore waits for the node to rejoin (`ES_REJOIN_TIMEOUT`) and, only with the marker, resets allocation, waits for yellow and removes the marker. `ES_URL` (required; userinfo sent as basic auth, never printed), `ES_NODE_NAME` (default: the host name), `ES_POLL_INTERVAL` (default `5s`) and `ES_REJOIN_TIMEOUT` (default `300s`), systemd time spans in which a bare number is seconds. One fleet lock group per cluster with one slot keeps a second node from draining while the first recovers |
| `reboot-orchestrator-logged-in-users` | `logged-in-users.hook`, precondition | Lists logind sessions over D-Bus. 75 while any `user`-class session that is not closing has a TTY or a remote host, the reason naming the users; each such attempt also sends a `wall` message that a reboot is waiting for them to log out. Exit 0 while `/run/reboot-orchestrator/allow-logged-in-users` exists (in `/run`, so the override ends with the reboot) |

Why these exit codes. Puppet and Docker block (1), as in-house: a failed
Puppet run or an opt-out container holds the host for the night. So do an
unfinished dpkg and a degraded array that is not rebuilding: a human has to
look. A running apt, a rebuild and a quorum-critical RabbitMQ node clear by
themselves, so they retry (75); a long rebuild ends the run
`window_closed`, and the next window tries again. Firing
alerts and logged-in users usually clear within a window, so they retry
(75). A Prometheus that cannot be queried blocks rather than retries: a run
that ends `window_closed` night after night does not raise
`consecutive_unsuccessful_runs`, a `blocked` one does.

The docs for `-prometheus` carry kured's warning: the selector must not match
the alerts the reboot itself causes (a host going down, its services
restarting), or every reboot blocks the next host; ignoring
`RebootOrchestrator.*` alone is not enough.

The docs for `-logged-in-users` name `pam_systemd`'s `inhibit=` (systemd ≥
262) as the native alternative: a login holds a shutdown inhibitor, which the
runner honours (§7.4 step 5).

Not shipped: an apt security-updates collector. Debian's and Ubuntu's
`prometheus-node-exporter-collectors` exports `apt_upgrades_pending{origin}`;
the docs show `apt_upgrades_pending{origin=~".*-security.*"}` for pending
security updates.

**Examples,** files in `contrib/examples/`, not packaged, each with tests
that run it against fakes:
- `swarm-auto-drain.hook`: drain is `POST /acquire` to the public
  `matchory/swarm-auto-drain` coordinator (a public project, so naming it is
  no Matchory assumption, §2) (`SWARM_AUTO_DRAIN_URL`); 200
  drained, 409 (no free slot) and 503 (quorum) exit 75, anything else 1.
  Restore is `POST /release`, which acts only if this node holds a slot, so
  a node drained by hand stays drained.
- `skeleton.py` (Python 3, standard library only) and `skeleton.sh` (POSIX
  sh): a complete drain hook to copy, showing the reason file, 75 versus 1,
  recording in `$STATE_DIRECTORY` that the service was already drained, an
  idempotent restore that waits for its service, and the restore context.

The integrations kept as examples rather than packages (Nomad, Consul, Ceph,
Pacemaker, Patroni, etcd, Kafka) come with the docs site's cookbook.

**Alert rules** in `contrib/prometheus/reboot-orchestrator.rules.yml`, with
`promtool test rules` tests beside them. Thresholds are defaults to copy and
change:

| Alert | Fires when |
|---|---|
| `RebootOrchestratorRebootOverdue` | Reboot required for more than 7 days |
| `RebootOrchestratorUnsuccessfulRuns` | `consecutive_unsuccessful_runs` ≥ 3 |
| `RebootOrchestratorHostDidNotReturnHealthy` | A reboot started more than 1h ago and no health check has succeeded since, or the last health check failed |
| `RebootOrchestratorPaused` | Paused for 24h |
| `RebootOrchestratorMetricsStale` | `reboot-orchestrator-status.prom` older than 2h (an invalid config stops the hourly `metrics` from writing it) |

### 7.10 Packaging and releases

**Packages.** `.deb` packages for amd64 and arm64 of the core and each
contrib package, and tarballs of the core binary, built by goreleaser. The
timer ships disabled.

**Versions.** Tags `vX.Y.Z`, semantic versioning; the package version is the
tag without `v`. The first public release is `v0.1.0`; the public API (§5)
freezes at `v1.0.0`.

**Signing key.** A dedicated release key: an offline primary key for
certification only, and a signing subkey. The primary key's secret lives in
a Bitwarden secure note, nowhere else. Only the signing subkey's secret
goes into the GitHub environment `release`, which only `v*` tags can deploy
to. The subkey signs the apt repository's `Release` (as `InRelease` and
`Release.gpg`) and `checksums.txt` (as `checksums.txt.asc`). The public key
and its fingerprint are in the README and served from the apt repository.
Generating, renewing and rotating the key are steps in `docs/releasing.md`;
they are done by hand.

**Release workflow,** on a pushed `v*` tag:
1. goreleaser builds everything and creates the GitHub Release with the
   packages, tarballs, `checksums.txt` and `checksums.txt.asc`.
2. The apt repository is built from the newest 5 releases (downloaded from
   GitHub Releases, so a Pages deploy that replaces the whole site keeps the
   older versions): `pool/main/…`, `dists/stable/main/binary-{amd64,arm64}/`,
   metadata by `apt-ftparchive`, signed with the subkey.
3. It is deployed to GitHub Pages under `/apt/`
   (`https://matchory.github.io/reboot-orchestrator/apt/`) with the public
   key as `reboot-orchestrator-archive-keyring.gpg`.

The Pages site is shared: the docs site at its root, the apt repository under
`/apt/`. A deploy replaces the whole site, so every deploy carries both.
Signing stays in tag builds: the release workflow builds and signs the apt
repository as above and attaches it to the GitHub Release as
`apt-repository.tar.gz` (it is not listed in `checksums.txt`; its own
`InRelease` is what apt verifies). The Pages workflow (§7.12) unpacks the
newest Release's archive under `/apt/` and never holds the signing key. It
deploys on a docs change on `main`, after each release, and by hand; the
`github-pages` environment allows `main` and `v*`. Before the first release
there is no archive, and the site deploys without `/apt/`.

Install, as the README shows it: the keyring into `/etc/apt/keyrings/`, an
apt source `deb [signed-by=…] <Pages URL> stable main`.

**Before publication.** The repository stays private until it is published,
and nothing is published before then: no tag, no Release, no Pages site.
The first tag comes when the repository goes public, before the first
install in production. Until then, and after, every push and every PR
exercises the release path without publishing: CI's integration job makes a
snapshot build (goreleaser's own signing skipped), builds the apt repository
with `scripts/build-apt-repo.sh` and a key generated in each distro's test
container, and installs the core and every contrib package from it with
`apt` (as a `file:` source with `signed-by=`). The tag workflow itself runs
only on tags.
Enabling Pages and creating the `release` environment are steps in
`docs/releasing.md`, done at publication.

Actions are pinned by commit SHA.

### 7.11 Testing

- Go unit tests for config and hook parsing, merging, masking, ordering,
  windows (midnight, DST).
- Every case in the in-house version's runner and post-boot tests
  (`spec/scripts/safe_reboot_test.sh`, `safe_reboot_postcheck_test.sh` in
  `matchory/platform`) gets a counterpart (conformance).
- Integration tests in a systemd container per target distro: transient
  units, targets, inhibitors, the stop batch and its restart on failure.
- Contrib helpers: unit tests against fakes (an Engine API and a query API
  served over `httptest`, a Unix socket for Docker; summary fixtures for
  Puppet; a fake logind; fixture `/sys` and dpkg trees; fake `zpool` and
  RabbitMQ CLIs; an Alertmanager API over `httptest`). In the containers, each contrib package installs,
  and `run --dry-run` lists its hook (or its skip, for `-prometheus` without
  config).
- `test-hook`: unit tests for each result and refusal; in the containers,
  a drain and its restore run through it as real transient units, and the
  restore sees `REBOOT_ORCHESTRATOR_RESTORE`.
- The examples: `skeleton.py` and `skeleton.sh` run as a drain and both
  restores against a fake service; `skeleton.sh` also through `test-hook`
  in the containers (the images have no Python).
- The docs site: the build, formatting, type checks and the link checker
  (which also checks every Markdown file's links in the repository) on every
  pull request that touches docs; the tier-2 examples run against fakes.
- Alert rules: `promtool test rules`, one test per alert, firing and not
  firing.
- **End-to-end VM test** (`test/e2e/`), a CI job per target distro on
  GitHub-hosted runners with KVM, amd64 only (arm64 packages are covered by
  the container tests on arm64 runners, below). QEMU boots the distro's cloud image (pinned by serial and
  the checksum the distro publishes, bumped by hand, cached), with cloud-init seeding an SSH key. A
  fake FleetLock server runs on the runner, reachable from the guest. The
  test installs the snapshot `.deb`, adds a drain hook that writes a marker
  on drain and another on restore, configures the fleet lock and the
  textfile directory, enables the timer, creates `/run/reboot-required` and
  runs `run --ignore-maintenance-window`. After the guest is back it checks:
  `boot_id` changed; the drain and restore markers exist, in that order; the
  health check succeeded (`reboot_orchestrator_health_check_success 1`); the
  fake server saw `pre-reboot` before the reboot and `steady-state` after;
  `status` shows no pending restore and no lock held. Runs on PRs and `main`.
- **Runners.** The integration and package-install container tests run per
  distro on amd64 and, on arm64 runners (`ubuntu-24.04-arm`), for the arm64
  packages. While the repository is private, runners it cannot get (arm64,
  KVM for the VM test) may be unavailable: the first PR of this work probes
  them. A job whose runner is unavailable is built and committed but
  switched off until publication, when it is switched on; the first tag
  waits until every such job has passed once. Before then, those packages
  are built but not installed in CI.

### 7.12 User docs and the docs site

**Who it is for.** Operators deciding whether the tool fits and then
running it, hook authors, and agents answering "how do I reboot my servers
safely with X": every fact in one place, every page also as plain Markdown.

**The site** is published at `https://matchory.github.io/reboot-orchestrator/`
from `website/`, a copy of the site of `matchory/tslink` (Astro, Tailwind,
Pagefind search, a sitemap, pages dated from git, a raw `.md` route beside
every page, `/llms.txt` listing them, a link checker), adapted: name, nav,
accent colour, landing page. It is copied, not shared; nothing ties the two
sites together. It renders `docs/`, so every page reads the same on GitHub.
`docs/specs/` and `docs/releasing.md` are for maintainers and stay off the
site. `docs/STYLE.md`, adapted from tslink's, sets voice, page types and
frontmatter; `docs/README.md` is the table of contents.

**Page types and pages** (the four kinds of tslink's docs; the current
pages' content is redistributed, none of it dropped):

- **Tutorial:** `getting-started.md`: install on one test host, add a
  precondition hook, `run --dry-run`, enable the timer, require a reboot
  and watch it happen (`run --ignore-maintenance-window`), read `status`.
- **Guides**, one task each: install and upgrade (the apt repository, the
  fingerprint, the packages); choose maintenance windows (DST, randomized
  delay, the cutoff); write a hook (the skeletons, `test-hook`, the
  checklist for a restore); coordinate a fleet (FleetLock, lock groups,
  a FleetLock server); monitor (metrics, the alert rules,
  `apt_upgrades_pending`); pause and recover a stuck host; replace
  unattended-upgrades' `Automatic-Reboot`; move from kured or a homegrown
  reboot script; troubleshoot (symptom to cause).
- **Cookbook**, a section of the guides, one problem per page: the hook,
  why it is safe, what to adjust, and the tested file in
  `contrib/examples/`. Every hook file a recipe shows is a file there, at
  least parsed by a test; a script beside it runs against fakes. The
  stop-hook recipe uses PostgreSQL; the lock-group recipe shows
  configuration, not a hook. Recipes: wait for a backup (`defer-while-active`);
  nobody logged in; stop a database cleanly (stop hook); check a service
  after boot (health hook); silence alerts; one host per cluster at a time
  (lock groups); a Docker Swarm worker (swarm-auto-drain); Elasticsearch;
  RabbitMQ; a Nomad client; a Consul agent; a Ceph OSD host; a Pacemaker
  node; a Patroni (PostgreSQL) member; an etcd member; a Kafka broker.
  Where a contrib package covers the case, the recipe says when to use it
  and links its reference page. And an FAQ: why did it not reboot, reboot
  now, RHEL and other distributions, containers, how it differs from
  kured and unattended-upgrades, running without a fleet lock.
- **Reference**, every fact about one interface: configuration (§7.2);
  hook files (§7.3); the hook contract and the environment a hook runs in
  (§7.4, §7.6); `rebootctl` commands (§7.8); metrics (§7.7); the alert
  rules; files and paths; one page per contrib package, with an overview of what they share.
- **Explanation**, why it works this way: how a run works (the gates,
  retries, the cutoff); drains and restores (records, the restore
  context); the fleet lock and the circuit breaker; compared with kured,
  Zincati, CAU and unattended-upgrades (§4); the security model (root,
  hooks as root, credentials in env files, what reaches logs and metrics).

The README shrinks to what the tool is, the install commands, a minimal
example and a link to the site.

**Tier-2 examples** (`contrib/examples/`), each a hook file and, where the
logic needs more than one command, a POSIX sh script, all tested against
fake CLIs or HTTP APIs as the existing examples are, and each honouring the
contract: a restore that is idempotent, waits for its service, and leaves a
node an operator drained drained.
- Nomad client: drain `nomad node drain -self -enable` (with a deadline);
  restore re-enables eligibility.
- Consul agent: `consul maint -enable` / `-disable`.
- Ceph OSD host: precondition `HEALTH_OK`; drain sets `noout` (a
  cluster-wide flag, so one lock group per cluster with one slot); restore
  unsets it and waits for `HEALTH_OK`.
- Pacemaker node: `pcs node standby` / `unstandby`.
- Patroni member: precondition the cluster healthy with no member lagging;
  drain switches the leader away if this member leads; restore waits for
  the member to run and stream again.
- etcd member: precondition every member healthy and the cluster large
  enough to keep quorum without this one.
- Kafka broker: precondition no under-replicated or under-min-ISR
  partitions.

**The Pages workflow** (`.github/workflows/pages.yml`): on a pull request
touching `docs/`, `website/` or Markdown, it builds the site and runs the
link checker without deploying; on `main`, after a release and by hand it
builds the site, adds the newest `apt-repository.tar.gz` under `apt/` and
deploys (§7.10). The release workflow builds the apt repository, attaches
it, and calls the Pages workflow (a release made with `GITHUB_TOKEN`
starts no other workflow by event). While the repository is private the
deploy is skipped, as the VM test is (§7.11), and builds still run;
publication switches it on. Node and pnpm versions are
pinned as in tslink, Actions by SHA. Dependabot, the organisation's
default, keeps the Go module, the Actions and the site's packages current
(`.github/dependabot.yml`, from the organisation's template).
## 8. Left to the builder

Go module layout and CLI library; the site's adaptations beyond name, nav
and colour; each tier-2 example's exact commands and API calls; the matcher parser for
`ALERTMANAGER_MATCHERS`; how `-rabbitmq` tells a critical node from a CLI
that cannot run, and detects maintenance mode; what `-storage` reads from
`zpool status`; exact D-Bus calls; how contrib helpers
parse Puppet's summary within the dependency limit; the ES example script's
language and API calls; the VM test's harness; exact alert expressions; log
wording.
