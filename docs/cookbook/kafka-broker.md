---
title: Kafka broker
description: Reboot a Kafka broker only while every partition has its full set of in-sync replicas.
category: guide
tags: [kafka, replication, precondition]
---

# Kafka broker

A broker going down while a partition is already under-replicated can take the partition offline. This precondition waits until replication is complete.

```ini
[Hook]
Description=No Kafka partition is under-replicated
Phase=precondition
ExecStart=/usr/local/libexec/kafka.sh check
EnvironmentFile=-/etc/reboot-orchestrator/contrib/kafka.env
```

The file: [`contrib/examples/kafka.hook`](../../contrib/examples/kafka.hook).

The script: [`contrib/examples/kafka.sh`](../../contrib/examples/kafka.sh).

Install the script and the hooks:

```bash
sudo install -m 0755 kafka.sh /usr/local/libexec/kafka.sh
sudo install -m 0644 kafka.hook /etc/reboot-orchestrator/hooks/
sudo rebootctl verify
```

Try them before a real reboot: [`rebootctl test-hook`](../guides/write-a-hook.md#try-it).

## Why it's safe

It defers while any partition is under-replicated or under its min ISR, usually because a broker that rebooted earlier is still catching up, so brokers reboot one after another without overlapping. A broker that can't be asked blocks the reboot.

It cannot keep a topic whose replication factor equals its `min.insync.replicas` writable with `acks=all` while the broker is down: every partition with a replica here drops below its min ISR until the broker is back. Give such topics a replication factor one above their min ISR.

## Adjust

Set `KAFKA_BOOTSTRAP_SERVER`, and `KAFKA_TOPICS` if `kafka-topics.sh` isn't on `PATH` (it is in `/opt/kafka/bin` in many installs). Give the brokers one [lock group](one-host-per-cluster.md). Kafka's own controlled shutdown moves partition leadership when the broker stops; nothing more is needed.
