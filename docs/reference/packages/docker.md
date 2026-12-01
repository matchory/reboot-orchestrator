---
title: reboot-orchestrator-docker
description: Let a running container opt its host out of reboots with a label.
category: reference
tags: [docker, containers, precondition]
---

# reboot-orchestrator-docker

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
