---
title: Elasticsearch node
description: Reboot an Elasticsearch node without the cluster copying its shards elsewhere.
category: guide
tags: [elasticsearch, drain]
---

# Elasticsearch node

Install the package, and give the cluster's nodes one [lock group](one-host-per-cluster.md):

```bash
sudo apt install reboot-orchestrator-elasticsearch
```

```bash
# /etc/reboot-orchestrator/contrib/elasticsearch.env, mode 0600
ES_URL=https://reboots:secret@localhost:9200
```

Its drain waits for a green cluster, restricts shard allocation to primaries, so the cluster doesn't copy the node's
shards while it's down, and flushes. Its restore waits for the node to rejoin and lifts the restriction. An
allocation restriction an operator set is left alone. Every setting:
[elasticsearch](../reference/packages/elasticsearch.md).

## When to use it

On every node of a cluster whose indices have replicas. With indices without replicas, the drain defers until they
have one (`REQUIRE_REPLICAS=0` skips that check, and the index is unavailable while its node reboots).
