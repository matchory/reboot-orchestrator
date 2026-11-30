---
title: Docker Swarm worker
description: Drain a Docker Swarm node before its reboot, so its tasks move first.
category: guide
tags: [docker, swarm, drain]
---

# Docker Swarm worker

A Swarm node going down takes its tasks with it until Swarm notices. Draining it first moves them. A worker can't
drain itself (only managers change node availability), so the example asks a
[swarm-auto-drain](https://github.com/matchory/swarm-auto-drain) coordinator to do it:

```ini
[Hook]
Description=Drain this Docker Swarm node through swarm-auto-drain
Phase=drain
ExecStart=/usr/local/libexec/swarm-auto-drain.sh drain
ExecRestore=/usr/local/libexec/swarm-auto-drain.sh restore
EnvironmentFile=-/etc/reboot-orchestrator/contrib/swarm-auto-drain.env
```

The file: [`contrib/examples/swarm-auto-drain.hook`](../../contrib/examples/swarm-auto-drain.hook).

The script: [`contrib/examples/swarm-auto-drain.sh`](../../contrib/examples/swarm-auto-drain.sh).

Install the script and the hook:

```bash
sudo install -m 0755 swarm-auto-drain.sh /usr/local/libexec/swarm-auto-drain.sh
sudo install -m 0644 swarm-auto-drain.hook /etc/reboot-orchestrator/hooks/
sudo rebootctl verify
```

## Why it's safe

The coordinator drains only as many nodes at once as the cluster allows: 409 (no free slot) and 503 (the managers
would lose quorum) are temporary failures, retried. The restore asks it to make the node active again, and it acts
only if it drained the node, so a node an operator drained stays drained.

## Adjust

Set `SWARM_AUTO_DRAIN_URL`, the coordinator's base URL, in
`/etc/reboot-orchestrator/contrib/swarm-auto-drain.env`; it may carry `user:password@`, and reaches `curl` on its
standard input, never its command line. The script needs `curl`. Containers that must hold the
reboot themselves can carry a label: [docker](../reference/packages/docker.md).
