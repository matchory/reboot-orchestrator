# Security policy

Report a vulnerability privately through
[GitHub's vulnerability reporting](https://github.com/matchory/reboot-orchestrator/security/advisories/new),
not in a public issue. reboot-orchestrator runs as root and reboots hosts, so a bug that lets someone trigger, block
or skip a reboot, run a hook they shouldn't, or bypass a gate counts as a vulnerability.

Include the version (`dpkg-query -W reboot-orchestrator`), what you did and what happened. Confirmed issues are fixed
in a new release; older versions get no backports.

Releases and the apt repository are signed with the release key whose fingerprint is in the
[README](README.md#install). A package or archive that doesn't verify against it isn't ours.
