#!/bin/sh
# Runs the integration tests in a container with systemd as PID 1, per distro.
# A second, fresh container per distro installs the .debs built by goreleaser
# from a signed apt repository built with scripts/build-apt-repo.sh
# and runs the package tests.
# run.sh [debian12 debian13 ubuntu2404 ubuntu2604]
set -eu
cd "$(dirname "$0")/../.."
distros=${*:-debian12 debian13 ubuntu2404 ubuntu2604}
package_tests='^(TestInstallLeavesTimerDisabled|TestGeneratorDropinPresent|TestTimerEnableShowsNextElapse|TestVerifyCleanInstall|TestRestoreAndHealthCheckDoNotDelayBoot|TestReinstallKeepsOperatorState|TestRemoveRefusedWhileRunInProgress|TestRemoveCleansUp|TestReinstallAfterRemoveRestoresState|TestContribHooksInstalled|TestContribDryRunListsHooks|TestVerifyWithContrib|TestCommandIsRebootctl)$'
arch=$(docker version --format '{{.Server.Arch}}')
out=$(mktemp -d)
ct=
cleanup() {
	[ -z "$ct" ] || docker rm -f "$ct" >/dev/null || true
	rm -rf "$out"
}
trap cleanup EXIT

# Before the GOOS/GOARCH exports below: the goreleaser tool itself runs on the
# host. CI calls this script, so the pin lives only here. goreleaser needs a
# newer Go than go.mod's, hence the toolchain download CI's GOTOOLCHAIN=local
# would otherwise forbid. goreleaser is pinned by version (checksum-verified
# through the Go sum database) and not tracked by Dependabot or Renovate:
# bump it by hand.
GOTOOLCHAIN=auto go run github.com/goreleaser/goreleaser/v2@v2.20.3 release --snapshot --clean --skip=archive,sign
debs=$(ls dist/*_"$arch".deb)

export CGO_ENABLED=0 GOOS=linux GOARCH="$arch"
go build -o "$out/rebootctl" ./cmd/rebootctl
go build -o "$out/logged-in-users" ./contrib/logged-in-users
go test -c -tags integration -o "$out/integration.test" ./test/integration

# boot starts a container with systemd as PID 1 for a distro and waits for it.
boot() {
	ct=$(docker run -d --privileged --cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw \
		--tmpfs /run --tmpfs /run/lock "reboot-orchestrator-it:$1")
	# "degraded" is fine: containers lack some hardware units. Polled, since
	# --wait gives up while the manager is not yet reachable.
	state=
	for _ in $(seq 120); do
		state=$(docker exec "$ct" systemctl is-system-running 2>/dev/null || true)
		case $state in running | degraded) break ;; esac
		sleep 1
	done
	case $state in
	running | degraded) echo "system $state" ;;
	*)
		echo "systemd did not boot: ${state:-unreachable}" >&2
		exit 1
		;;
	esac
}

for d in $distros; do
	echo "=== $d"
	docker build -q -t "reboot-orchestrator-it:$d" -f "test/integration/Dockerfile.$d" test/integration >/dev/null
	boot "$d"
	docker cp "$out/rebootctl" "$ct:/usr/bin/rebootctl"
	docker exec "$ct" mkdir -p /usr/libexec/reboot-orchestrator
	docker cp "$out/logged-in-users" "$ct:/usr/libexec/reboot-orchestrator/logged-in-users"
	docker cp contrib/examples "$ct:/examples"
	docker cp "$out/integration.test" "$ct:/integration.test"
	docker exec "$ct" /integration.test -test.v -test.timeout 5m -test.skip "$package_tests"
	docker rm -f "$ct" >/dev/null
	ct=

	echo "=== $d (package)"
	boot "$d"
	docker exec "$ct" mkdir /debs
	for f in $debs; do
		docker cp "$f" "$ct:/debs/"
		case $f in dist/reboot-orchestrator_*) docker cp "$f" "$ct:/reboot-orchestrator.deb" ;; esac
	done
	docker cp "$out/integration.test" "$ct:/integration.test"
	docker cp scripts/build-apt-repo.sh "$ct:/build-apt-repo.sh"
	docker cp scripts/build-apt-repo_test.sh "$ct:/build-apt-repo_test.sh"
	docker exec "$ct" sh /build-apt-repo_test.sh
	docker exec "$ct" sh -ec '
		export DEBIAN_FRONTEND=noninteractive
		# The release key shape: a certify-only primary, a signing subkey, and
		# only the subkey secret in the keyring that signs.
		export GNUPGHOME=$(mktemp -d)
		gpg --batch --passphrase "" --quick-gen-key "reboot-orchestrator CI <ci@invalid>" ed25519 cert never
		fpr=$(gpg --batch --list-keys --with-colons | awk -F: "/^fpr:/ {print \$10; exit}")
		gpg --batch --passphrase "" --quick-add-key "$fpr" ed25519 sign 2y
		subfpr=$(gpg --batch --list-keys --with-colons --with-subkey-fingerprints "$fpr" | awk -F: "/^fpr:/ {f = \$10} END {print f}")
		gpg --batch --armor --export "$fpr" >/tmp/public.asc
		gpg --batch --armor --export-secret-subkeys "$subfpr!" >/tmp/subkey-secret.asc
		export GNUPGHOME=$(mktemp -d)
		gpg --batch --import /tmp/public.asc /tmp/subkey-secret.asc
		if gpg --batch --list-secret-keys --with-colons "$fpr" | awk -F: "\$1 == \"sec\" && \$15 != \"#\" {f = 1} END {exit !f}"; then
			echo "primary secret in the signing keyring" >&2
			exit 1
		fi
		/build-apt-repo.sh /debs /repo "$fpr"
		echo "deb [signed-by=/repo/reboot-orchestrator-archive-keyring.gpg] file:/repo stable main" >/etc/apt/sources.list.d/reboot-orchestrator.list
		apt-get update >/tmp/apt-update.log 2>&1 || { cat /tmp/apt-update.log; exit 1; }
		cat /tmp/apt-update.log
		if grep -E "NO_PUBKEY|not signed|insecure" /tmp/apt-update.log; then echo "apt-get update warned about the repo signature" >&2; exit 1; fi
		apt-get install -y reboot-orchestrator reboot-orchestrator-puppet reboot-orchestrator-docker reboot-orchestrator-prometheus reboot-orchestrator-logged-in-users reboot-orchestrator-package-manager reboot-orchestrator-storage reboot-orchestrator-alertmanager-silence reboot-orchestrator-rabbitmq reboot-orchestrator-elasticsearch
	'
	docker exec "$ct" /integration.test -test.v -test.timeout 5m -test.run "$package_tests"
	docker rm -f "$ct" >/dev/null
	ct=
done
