# reboot-orchestrator documentation

These pages are published, with search, at <https://matchory.github.io/reboot-orchestrator/>. They read the same
here on GitHub. New to reboot-orchestrator? Start with the tutorial.

## Start here

- [Getting started](getting-started.md): install it on one test host, add a check, and watch it reboot the host.

## Guides

How to get one task done.

- [Install and upgrade](guides/install-and-upgrade.md): add Matchory's apt repository, install the packages, upgrade.
- [Choose maintenance windows](guides/choose-maintenance-windows.md): when hosts may reboot, across time zones and
  daylight saving time.
- [Write a hook](guides/write-a-hook.md): a check, drain or health check of your own, tried before a real reboot.
- [Coordinate a fleet](guides/coordinate-a-fleet.md): one host of a group at a time, with a FleetLock server.
- [Monitor](guides/monitor.md): metrics, the alert rules, and pending security updates.
- [Pause and recover](guides/pause-and-recover.md): hold a host, and bring back one that got stuck.
- [Replace unattended-upgrades' reboot](guides/replace-unattended-upgrades-reboot.md): keep the upgrades, reboot
  safely.
- [Move from kured or a homegrown script](guides/move-from-kured.md): map what you have onto hooks.
- [Troubleshoot](guides/troubleshoot.md): find the cause of a symptom.

## Cookbook

One case per page, each with a tested hook.

- [Wait for a backup](cookbook/wait-for-a-backup.md)
- [Nobody logged in](cookbook/nobody-logged-in.md)
- [Stop a database cleanly](cookbook/stop-a-database.md)
- [Check a service after boot](cookbook/check-a-service-after-boot.md)
- [Silence alerts](cookbook/silence-alerts.md)
- [One host per cluster at a time](cookbook/one-host-per-cluster.md)
- [Docker Swarm worker](cookbook/swarm-worker.md)
- [Elasticsearch node](cookbook/elasticsearch.md)
- [RabbitMQ node](cookbook/rabbitmq.md)
- [Nomad client](cookbook/nomad-client.md)
- [Consul agent](cookbook/consul-agent.md)
- [Ceph OSD host](cookbook/ceph-osd-host.md)
- [Pacemaker node](cookbook/pacemaker-node.md)
- [Patroni member](cookbook/patroni-member.md)
- [etcd member](cookbook/etcd-member.md)
- [Kafka broker](cookbook/kafka-broker.md)
- [FAQ](cookbook/faq.md)

## Reference

Every fact about one interface, to look up.

- [Configuration](reference/configuration.md): every key of `reboot-orchestrator.conf`.
- [Hook files](reference/hook-files.md): where hooks live, their keys, drop-ins and ordering.
- [Hook contract](reference/hook-contract.md): exit codes, variables, the environment a hook runs in, target
  members.
- [rebootctl](reference/commands.md): every command.
- [Metrics](reference/metrics.md): the metrics files and every metric.
- [Alert rules](reference/alert-rules.md): the shipped Prometheus rules.
- [Files and paths](reference/files-and-paths.md): units, directories and state.
- [Packages](reference/packages/overview.md): turning them on and off, settings; and each one:
  [puppet](reference/packages/puppet.md), [docker](reference/packages/docker.md),
  [prometheus](reference/packages/prometheus.md), [logged-in-users](reference/packages/logged-in-users.md),
  [dpkg](reference/packages/dpkg.md), [storage](reference/packages/storage.md),
  [alertmanager-silence](reference/packages/alertmanager-silence.md), [rabbitmq](reference/packages/rabbitmq.md),
  [elasticsearch](reference/packages/elasticsearch.md).

## Explanation

Why reboot-orchestrator works the way it does.

- [How a run works](explanation/how-a-run-works.md): the gates, the retries and the cutoff.
- [Drains and restores](explanation/drains-and-restores.md): why every drain is undone, and when.
- [The fleet lock](explanation/fleet-lock.md): one host at a time, and the circuit breaker.
- [Compared with other tools](explanation/compared-with.md): kured, Zincati, Windows CAU, unattended-upgrades.
- [Security model](explanation/security-model.md): what runs as root, and what reaches logs and metrics.

## For maintainers

- [Style guide](STYLE.md): how these pages are written.
- [Releasing](releasing.md): the release key, the workflows, publication.
- [Design spec](specs/2026-11-29-reboot-orchestrator-design.md).
