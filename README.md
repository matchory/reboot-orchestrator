# reboot-orchestrator

kured for systemd hosts. reboot-orchestrator reboots a plain systemd host,
VM or bare metal, when it needs a reboot, inside a maintenance window, and
only after the services on it agree:

1. **Preconditions** check that a reboot is safe now.
2. **Drains** move work and traffic off the host.
3. **Stops** shut services down in their own order.
4. The host reboots.
5. **Restores** undo the drains, and a **health check** proves the host came
   back healthy.

Every gate fails closed: a missing, unreadable or invalid input never leads
to a reboot. A [FleetLock](https://coreos.github.io/zincati/development/fleetlock/protocol/)
server can limit how many hosts reboot at once; a host that fails its health
check keeps its lock, so a fleet stops rebooting until someone looks.
Metrics for node_exporter's textfile collector show what each host did.

It needs Linux with systemd 252 or newer. Packages are built for amd64 and
arm64; the distributions they are tested on are the matrix in
[`.github/workflows/ci.yml`](.github/workflows/ci.yml).

## Install

From the apt repository on GitHub Pages:

```sh
sudo install -d -m 0755 /etc/apt/keyrings
sudo curl -fsSLo /etc/apt/keyrings/reboot-orchestrator-archive-keyring.gpg \
  https://matchory.github.io/reboot-orchestrator/apt/reboot-orchestrator-archive-keyring.gpg
gpg --show-keys /etc/apt/keyrings/reboot-orchestrator-archive-keyring.gpg
```

Check that the fingerprint gpg shows is the release key's:

```
<FINGERPRINT>
```

Then add the source and install:

```sh
echo 'deb [signed-by=/etc/apt/keyrings/reboot-orchestrator-archive-keyring.gpg] https://matchory.github.io/reboot-orchestrator/apt/ stable main' |
  sudo tee /etc/apt/sources.list.d/reboot-orchestrator.list
sudo apt update
sudo apt install reboot-orchestrator
```

The packages and a signed `checksums.txt` are also attached to each
[GitHub Release](https://github.com/matchory/reboot-orchestrator/releases).
With `checksums.txt`, `checksums.txt.asc` and the downloaded files in the
current directory, check them against the keyring above (`--keyring` needs a
path with a `/`, or gpg looks for the file in `~/.gnupg`):

```sh
gpg --no-default-keyring --keyring /etc/apt/keyrings/reboot-orchestrator-archive-keyring.gpg \
  --verify checksums.txt.asc checksums.txt
sha256sum --check --ignore-missing checksums.txt
```

Installing changes nothing about when the host reboots. The package enables
the restore, health-check and metrics units, never the timer.

## Enable

Set the maintenance window and anything else in
`/etc/reboot-orchestrator/reboot-orchestrator.conf` (see
[configuration](docs/configuration.md)), check it, and enable the timer:

```sh
sudo rebootctl verify
sudo rebootctl run --dry-run
sudo systemctl enable --now reboot-orchestrator.timer
```

From then on the host reboots itself when a reboot is required (by default,
when `/run/reboot-required` exists). A host whose timer stays disabled never
reboots itself and still gets metrics, restores and health checks.

## Pause

To hold an enabled host for a while, with a reason others can read:

```sh
sudo rebootctl pause --reason "database migration until Friday"
sudo rebootctl status
sudo rebootctl unpause
```

A pause is a state file outside configuration management's reach and lasts
until `unpause`. A paused run ends with outcome `paused`.

## Documentation

- [Configuration](docs/configuration.md): every key, maintenance windows and
  DST, drop-ins.
- [Hooks](docs/hooks.md): the contract for writing preconditions, drains,
  stops and health checks.
- [Contrib](docs/contrib.md): the integration packages (Puppet, Docker,
  Prometheus, logged-in users, dpkg, RAID and ZFS, Alertmanager, RabbitMQ,
  Elasticsearch), the example hooks and the alert rules.
- [Operations](docs/operations.md): status, metrics, and recovering a host
  that is stuck.
- [Releasing](docs/releasing.md): the release key, the workflow and
  publication.

## License

MIT, see [LICENSE](LICENSE).
