---
title: reboot-orchestrator-rabbitmq
description: Hold the reboot while a RabbitMQ node is quorum critical, and put it into maintenance mode before.
category: reference
tags: [rabbitmq, quorum, drain]
---

# reboot-orchestrator-rabbitmq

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
