---
title: Packages
description: The contrib packages, what each adds, and how they are turned on, configured and turned off.
category: reference
tags: [packages, contrib, settings]
---

# Packages

Integrations ship as packages of their own, from the same repository and release as the core. Each depends on
`reboot-orchestrator` and installs its hook (two for RabbitMQ) into `/usr/lib/reboot-orchestrator/hooks/` and one
helper into `/usr/libexec/reboot-orchestrator/`. As with any Debian package, installing it turns it on: installing
`reboot-orchestrator-docker` is the decision to gate reboots on Docker. To turn one off, remove the package or
[mask its hook](../hook-files.md#drop-ins-and-masking).

| Package | Hook | Settings file |
| --- | --- | --- |
| [`reboot-orchestrator-puppet`](puppet.md) | `puppet.hook`, precondition | `puppet.env` |
| [`reboot-orchestrator-docker`](docker.md) | `docker.hook`, precondition | `docker.env` |
| [`reboot-orchestrator-prometheus`](prometheus.md) | `prometheus-alerts.hook`, precondition | `prometheus-alerts.env`, required |
| [`reboot-orchestrator-logged-in-users`](logged-in-users.md) | `logged-in-users.hook`, precondition | none |
| [`reboot-orchestrator-dpkg`](dpkg.md) | `dpkg.hook`, precondition | none |
| [`reboot-orchestrator-storage`](storage.md) | `storage.hook`, precondition | none |
| [`reboot-orchestrator-alertmanager-silence`](alertmanager-silence.md) | `alertmanager-silence.hook`, drain | `alertmanager-silence.env`, required |
| [`reboot-orchestrator-rabbitmq`](rabbitmq.md) | `rabbitmq.hook`, precondition; `rabbitmq-drain.hook`, drain | `rabbitmq.env` |
| [`reboot-orchestrator-elasticsearch`](elasticsearch.md) | `elasticsearch.hook`, drain | `elasticsearch.env`, required |

## Settings

Settings are environment variables in `/etc/reboot-orchestrator/contrib/<name>.env`, read through the hook's
`EnvironmentFile=`. The packages ship no `.env` file; without one, the defaults apply, and a hook whose settings file
is required is skipped until it exists. A value that doesn't parse makes the hook fail (exit 1). Each helper's
`--help` lists its variables.

systemd reads the file by its `EnvironmentFile=` rules: quotes inside a value are kept, but a backslash is consumed,
so write `\\` for each backslash the helper should see. A file that holds credentials should be readable by root only
(`chmod 0600`).

## URLs with credentials

A URL setting may carry `user:password@` for basic auth. Percent-encode any character in the user or password other
than letters, digits and `-._~`: `/` as `%2F`, `@` as `%40`, `"` as `%22`, `\` as `%5C`. A URL that doesn't parse
makes the hook fail. Reasons, logs and metrics name the server only as scheme://host/path, never with credentials.
