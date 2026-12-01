---
title: reboot-orchestrator-puppet
description: Hold the reboot while Puppet runs, and block it after a failed or stale Puppet run.
category: reference
tags: [puppet, precondition]
---

# reboot-orchestrator-puppet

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
