# reboot-orchestrator

kured for systemd hosts. reboot-orchestrator reboots a plain systemd host, VM or bare metal, when it needs a reboot,
inside a maintenance window, and only after the services on it agree:

1. **Preconditions** check that a reboot is safe now.
2. **Drains** move work and traffic off the host.
3. **Stops** shut services down in their own order.
4. The host reboots.
5. **Restores** undo the drains, and a **health check** proves the host came back healthy.

Every gate fails closed: a missing, unreadable or invalid input never leads to a reboot. A
[FleetLock](https://coreos.github.io/zincati/development/fleetlock/protocol/) server can limit how many hosts reboot
at once; a host that fails its health check keeps its lock, so a fleet stops rebooting until someone looks. Hooks are
small programs in any language; packages cover Puppet, Docker, Prometheus, Alertmanager, dpkg, RAID and ZFS,
RabbitMQ and Elasticsearch, and the cookbook has tested hooks for Nomad, Consul, Ceph, Pacemaker, Patroni, etcd and
Kafka.

**Documentation: <https://matchory.github.io/reboot-orchestrator/>** (the same pages are in [`docs/`](docs/README.md)).

## Install

On Debian 12 or 13 or Ubuntu 24.04 or 26.04 (systemd 252 or newer), amd64 or arm64:

```bash
sudo install -d -m 0755 /etc/apt/keyrings
sudo curl -fsSLo /etc/apt/keyrings/reboot-orchestrator-archive-keyring.gpg \
  https://matchory.github.io/reboot-orchestrator/apt/reboot-orchestrator-archive-keyring.gpg
sudo apt update && sudo apt install gpg
gpg --show-keys /etc/apt/keyrings/reboot-orchestrator-archive-keyring.gpg
```

Check that the fingerprint gpg shows is the release key's:

```text
4603E7BF38C37A777ED68161D37C0F361E5866D3
```

Then add the source and install:

```bash
echo 'deb [signed-by=/etc/apt/keyrings/reboot-orchestrator-archive-keyring.gpg] https://matchory.github.io/reboot-orchestrator/apt/ stable main' |
  sudo tee /etc/apt/sources.list.d/reboot-orchestrator.list
sudo apt update
sudo apt install reboot-orchestrator
```

Installing changes nothing about when the host reboots.

## A minimal setup

Hold the reboot while a backup runs, check what a run would do, and turn reboots on:

```bash
sudo tee /etc/reboot-orchestrator/hooks/backup.hook <<'EOF'
[Hook]
Description=No backup is running
Phase=precondition
ExecStart=/usr/bin/rebootctl defer-while-active 'backup-*.service'
EOF
sudo rebootctl verify
sudo rebootctl run --dry-run --ignore-maintenance-window
sudo systemctl enable --now reboot-orchestrator.timer
```

From then on the host reboots itself in its maintenance window (by default 01:00 to 04:00 UTC) whenever
`/run/reboot-required` exists. Next: [Getting started](docs/getting-started.md), then the
[cookbook](docs/cookbook/faq.md) for your services.

## License

MIT, see [LICENSE](LICENSE).
