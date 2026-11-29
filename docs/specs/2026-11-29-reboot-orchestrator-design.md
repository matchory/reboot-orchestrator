# reboot-orchestrator — design

**Status:** Draft 2026-11-29, for review.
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
- Config keys, the hook contract, unit and target names and metric names are
  public API from 1.0 (semantic versioning).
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

## 7. Design

### 7.1 What ships

| File | Purpose |
|---|---|
| `/usr/bin/reboot-orchestrator` | The binary, all subcommands (§7.8) |
| `reboot-orchestrator.service` | Oneshot `reboot-orchestrator run` |
| `reboot-orchestrator.timer` | Fires at each maintenance window start; `OnCalendar=`/`RandomizedDelaySec=` come from the generator |
| `/usr/lib/systemd/system-generators/reboot-orchestrator-generator` | Writes the timer drop-in from the config (§7.2) |
| `reboot-orchestrator-restore.service` | `Type=exec` `reboot-orchestrator restore` after `network-online.target`, not waiting for `multi-user.target` and not holding up boot while restores run; `Restart=on-failure`, `RestartSec=5min` |
| `reboot-orchestrator-health-check.service` | `Type=exec` `reboot-orchestrator health-check` after `multi-user.target` and the restore service, not holding up boot; `RemainAfterExit=yes`, `Restart=on-failure`, `RestartSec=5min`. It may start while restores still run and retries until they are done (§7.4) |
| `reboot-orchestrator-metrics.{service,timer}` | Hourly `reboot-orchestrator metrics`; no-op when metrics are off |
| `reboot-orchestrator-{precondition,stop,health}.target` | §7.6; `RefuseManualStart=yes` |
| `/etc/reboot-orchestrator/reboot-orchestrator.conf` | Commented defaults, like `journald.conf` |
| `/usr/lib/reboot-orchestrator/hooks/` | Vendor hooks (empty in the core package) |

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
`reboot-orchestrator pause --reason <text>` is a temporary operator hold on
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
assignments win; an empty assignment resets a list. Unknown keys and
unparsable values are an error: `run` reports outcome `failed` with the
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
(`start` or `restore`) and `REBOOT_ORCHESTRATOR_REASON_FILE`.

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
- **Preconditions** must not change state; `run --dry-run` runs them.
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

**Run sequence** (`reboot-orchestrator run`):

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

**Health check** (`reboot-orchestrator health-check`), after boot:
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

`run`, `health-check` and the hourly `metrics` write them. Generic alert
rules ship in `contrib/prometheus/`: reboot overdue, unsuccessful runs in a
row, host did not return healthy, paused for 24h, metrics stale.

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

### 7.9 Contrib, in the same repo

Optional packages or example files:
- Puppet precondition: last run fresh and clean; temporary failure while a
  run is in progress.
- Docker precondition: blocked while a container carries a configurable
  label.
- Prometheus-alert precondition (kured's idea), with filters and the warning
  to exclude the reboot alerts themselves.
- Logged-in-user precondition: temporary failure while interactive sessions
  exist, with a wall message and an override file (Zincati's idea);
  `pam_systemd inhibit=` documented as the native alternative.
- apt security-updates collector (`node_security_updates_pending` today).
- Example drain hooks: `matchory/swarm-auto-drain`, Elasticsearch.

### 7.10 Packaging and releases

`.deb` packages and tarballs for amd64 and arm64 from tagged releases, on
GitHub Releases and a signed apt repository. The timer ships disabled.

### 7.11 Testing

- Go unit tests for config and hook parsing, merging, masking, ordering,
  windows (midnight, DST).
- Every case in the in-house version's runner and post-boot tests
  (`spec/scripts/safe_reboot_test.sh`, `safe_reboot_postcheck_test.sh` in
  `matchory/platform`) gets a counterpart (conformance).
- Integration tests in a systemd container per target distro: transient
  units, targets, inhibitors, the stop batch and its restart on failure.
- One end-to-end VM test that reboots and checks restore, health check,
  `boot_id` and metrics.

## 8. Left to the builder

Go module layout and CLI library; release tooling and apt repo hosting;
exact D-Bus calls; the test harness and how the VM test runs in CI; contrib
packaging split; log wording.
