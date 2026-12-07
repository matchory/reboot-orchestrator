# Security policy

Report a vulnerability privately through
[GitHub's vulnerability reporting](https://github.com/matchory/reboot-orchestrator/security/advisories/new),
not in a public issue. reboot-orchestrator runs as root and reboots hosts, so a bug that lets someone trigger, block
or skip a reboot, run a hook they shouldn't, or bypass a gate counts as a vulnerability.

Include the version (`dpkg-query -W reboot-orchestrator`), what you did and what happened. Confirmed issues are fixed
in a new release; older versions get no backports.

The apt repository at `deb.matchory.net` is signed with Matchory's key, whose fingerprint is in the
[README](README.md#install). Every package and archive of a Release carries a build provenance attestation from
the release workflow; [Install and upgrade](docs/guides/install-and-upgrade.md#install-without-the-repository) shows
how to check it. A package or archive that doesn't verify isn't ours.
