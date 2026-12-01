# Contrib

Integrations ship as packages of their own, from the same repository and
release as the core. Each depends on `reboot-orchestrator` and installs its
hook (two for RabbitMQ) into `/usr/lib/reboot-orchestrator/hooks/` and one helper into
`/usr/libexec/reboot-orchestrator/`. As with any Debian package, installing
it turns it on: installing `reboot-orchestrator-docker` is the decision to gate
reboots on Docker. To turn one off, remove the package or
[mask its hook](hooks.md#hook-files).

Settings are environment variables in
`/etc/reboot-orchestrator/contrib/<name>.env`, read through the hook's
`EnvironmentFile=`. The packages ship no `.env` file; without one, the
defaults below apply. A value that does not parse makes the hook fail (exit
1). Each helper's `--help` lists its variables.

A URL setting may carry `user:password@` for basic auth. Percent-encode
any character in the user or password other than letters, digits and
`-._~`: `/` as `%2F`, `@` as `%40`, `"` as `%22`, `\` as `%5C`. A URL that
does not parse makes the hook fail.

| Package | Hook | Settings file |
|---|---|---|
| `reboot-orchestrator-puppet` | `puppet.hook`, precondition | `puppet.env` |
| `reboot-orchestrator-docker` | `docker.hook`, precondition | `docker.env` |
| `reboot-orchestrator-prometheus` | `prometheus-alerts.hook`, precondition | `prometheus-alerts.env`, required |
| `reboot-orchestrator-logged-in-users` | `logged-in-users.hook`, precondition | none |
| `reboot-orchestrator-dpkg` | `dpkg.hook`, precondition | none |
| `reboot-orchestrator-storage` | `storage.hook`, precondition | none |
| `reboot-orchestrator-alertmanager-silence` | `alertmanager-silence.hook`, drain | `alertmanager-silence.env`, required |
| `reboot-orchestrator-rabbitmq` | `rabbitmq.hook`, precondition; `rabbitmq-drain.hook`, drain | `rabbitmq.env` |
| `reboot-orchestrator-elasticsearch` | `elasticsearch.hook`, drain | `elasticsearch.env`, required |

## reboot-orchestrator-puppet

Holds the reboot while Puppet is running or its last run was not clean.

- Exit 75 while `agent_catalog_run.lock` exists in
  `/opt/puppetlabs/puppet/cache/state/` or `/var/cache/puppet/state/`.
- Then reads the first `last_run_summary.yaml` it finds in
  `/opt/puppetlabs/puppet/public/`, `/opt/puppetlabs/puppet/cache/state/`,
  `/var/cache/puppet/public/` or `/var/cache/puppet/state/`. Exit 1 if there
  is none, it does not parse, the run is older than `PUPPET_MAX_AGE` or more
  than 5 minutes in the future (clock skew up to that is tolerated), or it
  had failed resources, resources that failed to restart, or failed events.

| Variable | Default | Meaning |
|---|---|---|
| `PUPPET_MAX_AGE` | `2h` | Oldest acceptable last run, a systemd time span. |

## reboot-orchestrator-docker

Lets a running container opt its host out of reboots, by carrying a label:

```sh
docker run --label reboot-orchestrator.block=true …
```

Exit 1 while any running container matches, the reason naming them. A host
without `dockerd` (`/usr/bin/dockerd` or `/usr/sbin/dockerd`) passes. With
`dockerd` installed, the helper asks the Engine API on `/run/docker.sock`
(no `docker` CLI needed); a missing socket, an error or no answer within 60
seconds is exit 1.

Only container labels count. A label under a Swarm service's
`deploy.labels` stays on the service, so put it in the service's `labels`,
which land on its containers.

| Variable | Default | Meaning |
|---|---|---|
| `DOCKER_BLOCK_LABEL` | `reboot-orchestrator.block=true` | Label that blocks, `key` or `key=value`. |

## reboot-orchestrator-prometheus

Defers the reboot while an alert about this host is firing. The helper runs
the instant query

```
ALERTS{alertstate="firing",<PROMETHEUS_ALERT_SELECTOR>,alertname!~"<PROMETHEUS_ALERT_IGNORE>"}
```

against any Prometheus-compatible query API. Any result: exit 75, the reason
naming the alerts. A query error, a status other than 200, or no answer within
30 seconds: exit 1, since firing alerts could not be ruled out.

The hook runs only once `/etc/reboot-orchestrator/contrib/prometheus-alerts.env`
exists; until then `run --dry-run` lists it as skipped.

| Variable | Default | Meaning |
|---|---|---|
| `PROMETHEUS_URL` | required | Base URL, `http` or `https`. `user:password@` in it is sent as basic auth. |
| `PROMETHEUS_ALERT_SELECTOR` | required | One or more label matchers that pick this host's alerts. `%H` is replaced by the host name. |
| `PROMETHEUS_ALERT_IGNORE` | `RebootOrchestrator.*` | Regular expression of alert names to ignore. |

```sh
# /etc/reboot-orchestrator/contrib/prometheus-alerts.env, mode 0600
PROMETHEUS_URL=https://reboots:secret@prometheus.example.com
PROMETHEUS_ALERT_SELECTOR=instance=~"%H(:[0-9]+)?"
```

systemd reads the file by its `EnvironmentFile=` rules: quotes inside a
value are kept, but a backslash is consumed, so write `\\` for each
backslash the helper should see. The file can hold credentials, so make it
readable by root only (`chmod 0600`). Reasons and errors name the server only as
scheme://host/path, never with credentials.

`%H` is substituted as it is, the host name as the kernel reports it. In a
regular-expression matcher (`=~`) the dots in a name such as `web-1.example.com`
match any character, and an unanchored pattern such as `%H.*` also matches
`web-10`: anchor what follows `%H`, as above.

An empty selector is an error rather than "every alert", which would let any
alert in the fleet hold every host.

**Filter out the alerts the reboot itself causes.** The selector must not
match the alerts a reboot raises (the host down, its services restarting,
scrape failures), or every reboot leaves alerts that block the next host. The
default ignore list covers only this project's own alerts; that alone is not
enough. kured gives its users the same warning.

## reboot-orchestrator-logged-in-users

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

## reboot-orchestrator-dpkg

Holds the reboot while dpkg is at work, and blocks it when dpkg left the
host half-updated. A reboot then can leave a kernel without its initramfs.
Only on hosts with dpkg (`ConditionPathExists=/var/lib/dpkg/status`).

- Exit 75 while a process holds `/var/lib/dpkg/lock-frontend` or
  `/var/lib/dpkg/lock`, or `apt-daily-upgrade.service` (unattended-upgrades)
  is running. The lock is only tested, never taken, so an apt run that starts
  meanwhile is not disturbed.
- Exit 1 if dpkg was interrupted (a file in `/var/lib/dpkg/updates/`), or a
  package is in any state but installed, not installed or config files left
  (half-installed, unpacked, half-configured, triggers pending or awaited,
  or flagged for reinstall). The reason names up to three. `sudo dpkg
  --configure -a` usually clears it.

No settings.

## reboot-orchestrator-storage

Holds the reboot while software RAID or ZFS rebuilds, and blocks it when
redundancy is lost and nothing is rebuilding it, so a human looks first.

- md, for every array in `/sys/block/md*/md/`: exit 75 while `sync_action`
  is `resync`, `recover` or `reshape`. Exit 1 if the array is degraded and
  not recovering. A `check` or `repair` (the monthly scrub) passes: it
  resumes after the reboot. Arrays without redundancy (raid0, linear) pass.
- ZFS, when `zpool` is installed and the module loaded (`/dev/zfs`): exit 75
  while a pool resilvers (dRAID's rebuild included), 1 for a pool that is
  not `ONLINE` and not resilvering, or when `zpool status` does not answer
  within 60 seconds. A scrub passes: it resumes after the reboot.
- A host with neither passes.

Anything degraded with nothing rebuilding it wins over a rebuild elsewhere:
the run is `blocked`, so a human looks, rather than retried.

A long rebuild ends the run `window_closed`; the next window tries again.

No settings.

## reboot-orchestrator-alertmanager-silence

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

As for `-prometheus`, make the file readable by root only and write `\\`
for each backslash. Unlike there, `%H` is quoted in `=~` and `!~` matchers,
so the dots of `web-1.example.com` match only dots; still anchor what follows
it, or `%H.*` also matches `web-10`.

## reboot-orchestrator-rabbitmq

For a RabbitMQ node installed on the host (both hooks run only with
`/usr/sbin/rabbitmq-upgrade` present and `rabbitmq-server.service` enabled,
so a broker that is installed but disabled does not hold reboots back). A broker in a container is drained by
whatever schedules the container.

- **Precondition** (`rabbitmq.hook`): exit 75 while the node is quorum
  critical, that is, its quorum queues would lose their majority if it went
  down (`rabbitmq-queues check_if_node_is_quorum_critical`); the reason
  names the queues. The queues' other replicas usually catch up within the
  window. Exit 1 if the node does not answer
  (`rabbitmq-diagnostics check_running`): with the node unreachable, the
  check cannot tell critical from fine.
- **Drain** (`rabbitmq-drain.hook`): `rabbitmq-upgrade drain` puts the node
  into maintenance mode: it closes client connections and moves queue
  leaders to other nodes. A node already in maintenance is left as it is,
  and that is recorded in the hook's `$STATE_DIRECTORY`.
- **Restore:** waits up to `RABBITMQ_START_TIMEOUT` for the node to run, then
  runs `rabbitmq-upgrade revive` if the node is still in maintenance and was
  not before the drain. A restart takes a node out of maintenance by
  itself, so after a reboot there is usually nothing left to do.

Whether the node is in maintenance is read from
`rabbitmq-diagnostics status --formatter json` (`is_under_maintenance`);
a status without that field fails the hook. The RabbitMQ CLI tools run as
root and find the Erlang cookie the way they do for root on the host.

| Variable | Default | Meaning |
|---|---|---|
| `RABBITMQ_START_TIMEOUT` | `5m` | How long the restore waits for the node to run, a systemd time span. |

## reboot-orchestrator-elasticsearch

Drains one Elasticsearch node. The hook runs only once
`/etc/reboot-orchestrator/contrib/elasticsearch.env` exists.

| Variable | Default | Meaning |
|---|---|---|
| `ES_URL` | required | This node's URL, `http` or `https`. `user:password@` in it is sent as basic auth. |
| `REQUIRE_REPLICAS` | `1` | `1`: defer while an index has no replica. `0`: skip that check. |
| `ES_NODE_NAME` | the host name | This node's name in the cluster. |
| `ES_POLL_INTERVAL` | `5s` | Between checks that the node has rejoined, a systemd time span (a bare number is seconds). |
| `ES_REJOIN_TIMEOUT` | `300s` | How long the restore waits for the node to rejoin. |

Messages name the server only as scheme://host/path. Give the settings file
mode 0600 when it holds credentials.

Drain defers (75) unless the cluster is green with no shards moving and,
unless `REQUIRE_REPLICAS=0`, every index (open or closed) has a replica. It
then sets `cluster.routing.allocation.enable` to `primaries` and flushes. A
transient `cluster.routing.allocation.enable=all` would override that
persistent setting, so the drain fails (exit 1) until it is removed.
Restore waits for the node to rejoin, resets allocation and waits for the
cluster to reach yellow.

The hook keeps one marker, `allocation-set-by-drain` in its state directory,
meaning "this hook restricted allocation":

- If allocation is already restricted when the drain starts and there is no
  marker, the restriction is an operator's: the drain leaves it alone, and so
  does the restore.
- Restore resets allocation only when the marker exists, then removes it.
  An operator's change to allocation made while the marker exists is reset
  too.

Give the cluster's nodes one fleet lock group with one slot, so a second node
cannot drain while the first still recovers.

## Alert rules

[`contrib/prometheus/reboot-orchestrator.rules.yml`](../contrib/prometheus/reboot-orchestrator.rules.yml)
holds generic alerts on the [metrics](operations.md#metrics); the expressions
and thresholds in it are defaults to copy and change:

| Alert | Fires when |
|---|---|
| `RebootOrchestratorRebootOverdue` | A reboot has been required for too long. |
| `RebootOrchestratorUnsuccessfulRuns` | Several runs in a row ended `blocked` or `failed`. |
| `RebootOrchestratorHostDidNotReturnHealthy` | A reboot started and no health check has passed since, or the last one failed. |
| `RebootOrchestratorPaused` | A host has stayed paused. |
| `RebootOrchestratorMetricsStale` | `reboot-orchestrator-status.prom` has not been rewritten for too long, usually an invalid configuration. |

Load the file like any rules file, for example in `prometheus.yml`:

```yaml
rule_files:
  - /etc/prometheus/rules/reboot-orchestrator.rules.yml
```

or with `vmalert -rule=…`. `RebootOrchestratorMetricsStale` reads
`node_textfile_mtime_seconds`, which node_exporter's textfile collector
exports. Tests for the rules are beside them, for
`promtool test rules reboot-orchestrator.rules.test.yml`; run them again after
a change.

## Pending security updates

There is no apt collector here: Debian's and Ubuntu's
`prometheus-node-exporter-collectors` package already exports
`apt_upgrades_pending{origin}`. Pending security updates are

```
apt_upgrades_pending{origin=~".*-security.*"}
```

## Example drain hooks

[`contrib/examples/`](../contrib/examples/) holds drain hooks to copy and
adapt; they are not packaged. `skeleton.sh` and `skeleton.py` are templates
for a hook of your own ([Writing hooks](hooks.md)). Install the script as
`/usr/local/libexec/<name>.sh` (executable), the hook into
`/etc/reboot-orchestrator/hooks/`, and the settings into
`/etc/reboot-orchestrator/contrib/<name>.env`.

### swarm-auto-drain

Drains a Docker Swarm node through a
[swarm-auto-drain](https://github.com/matchory/swarm-auto-drain) coordinator.
Needs curl.

| Variable | Meaning |
|---|---|
| `SWARM_AUTO_DRAIN_URL` | The coordinator's base URL. Required. May hold `user:password@`. |

The URL reaches curl on its standard input, never on its command line.

Drain is `POST /acquire`: 200 is drained; 409 (no free slot) and 503 (manager
quorum would break) exit 75; anything else exits 1. Restore is
`POST /release`, which acts only if this node holds a slot, so a node drained
by hand stays drained.
