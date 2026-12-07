#!/bin/sh
# Runs the integration tests in a container with systemd as PID 1, per distro.
# A second, fresh container per distro installs the .debs built by goreleaser
# with apt and runs the package tests.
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
GOTOOLCHAIN=auto go run github.com/goreleaser/goreleaser/v2@v2.20.3 release --snapshot --clean --skip=archive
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
	# apt resolves the packages' dependencies on each other and on the
	# distribution, as it does from deb.matchory.net.
	docker exec "$ct" sh -ec '
		export DEBIAN_FRONTEND=noninteractive
		apt-get update
		apt-get install -y /debs/*.deb
	'
	docker exec "$ct" /integration.test -test.v -test.timeout 5m -test.run "$package_tests"
	docker rm -f "$ct" >/dev/null
	ct=
done
