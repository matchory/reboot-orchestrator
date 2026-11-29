#!/bin/sh
# Runs the integration tests in a container with systemd as PID 1, per distro:
# run.sh [debian12 debian13 ubuntu2404 ubuntu2604]
set -eu
cd "$(dirname "$0")/../.."
distros=${*:-debian12 debian13 ubuntu2404 ubuntu2604}
arch=$(docker version --format '{{.Server.Arch}}')
out=$(mktemp -d)
ct=
cleanup() {
	[ -z "$ct" ] || docker rm -f "$ct" >/dev/null
	rm -rf "$out"
}
trap cleanup EXIT

export CGO_ENABLED=0 GOOS=linux GOARCH="$arch"
go build -o "$out/reboot-orchestrator" ./cmd/reboot-orchestrator
go test -c -tags integration -o "$out/integration.test" ./test/integration

for d in $distros; do
	echo "=== $d"
	docker build -q -t "reboot-orchestrator-it:$d" -f "test/integration/Dockerfile.$d" test/integration >/dev/null
	ct=$(docker run -d --privileged --cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw \
		--tmpfs /run --tmpfs /run/lock "reboot-orchestrator-it:$d")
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
	docker cp "$out/reboot-orchestrator" "$ct:/usr/bin/reboot-orchestrator"
	docker cp "$out/integration.test" "$ct:/integration.test"
	docker exec "$ct" /integration.test -test.v -test.timeout 5m
	docker rm -f "$ct" >/dev/null
	ct=
done
