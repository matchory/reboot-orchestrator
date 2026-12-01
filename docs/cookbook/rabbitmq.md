---
title: RabbitMQ node
description: Reboot a RabbitMQ node without its quorum queues losing their majority.
category: guide
tags: [rabbitmq, quorum queues, drain]
---

# RabbitMQ node

Install the package on each node that runs RabbitMQ on the host itself:

```bash
sudo apt install reboot-orchestrator-rabbitmq
```

Its precondition holds the reboot while the node is quorum critical: a quorum queue would lose its majority without
it. Its drain puts the node into maintenance mode, so clients reconnect elsewhere and queue leaders move off; its
restore takes it out again, unless an operator had put it there. Facts: [rabbitmq](../reference/packages/rabbitmq.md).

## When to use it

On RabbitMQ installed from packages. A broker in a container is drained by whatever runs the container, a
[Swarm drain](swarm-worker.md) for one. Give the cluster's nodes one [lock group](one-host-per-cluster.md).
