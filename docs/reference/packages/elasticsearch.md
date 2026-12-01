---
title: reboot-orchestrator-elasticsearch
description: Drain one Elasticsearch node by keeping allocation to primaries and flushing, and restore it after the reboot.
category: reference
tags: [elasticsearch, drain]
---

# reboot-orchestrator-elasticsearch

Drains one Elasticsearch node. The hook runs only once
`/etc/reboot-orchestrator/contrib/elasticsearch.env` exists.

| Variable | Default | Meaning |
|---|---|---|
| `ES_URL` | required | This node's URL, `http` or `https`. `user:password@` in it is sent as basic auth. |
| `REQUIRE_REPLICAS` | `1` | `1`: defer while an index has no replica. `0`: skip that check. |
| `ES_NODE_NAME` | the host name | This node's name in the cluster. |
| `ES_POLL_INTERVAL` | `5s` | Between checks that the node has rejoined, a systemd time span (a bare number is seconds). |
| `ES_REJOIN_TIMEOUT` | `300s` | How long the restore waits for the node to rejoin. |

How to write the file and the URL: [Packages](overview.md#settings).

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
