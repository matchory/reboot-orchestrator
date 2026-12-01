#!/bin/sh
# Boots a distro's cloud image under QEMU/KVM and runs TestRebootLifecycle
# against it. Expects the goreleaser snapshot in dist/.
# run.sh <debian12|debian13|ubuntu2404|ubuntu2604>
set -eu
cd "$(dirname "$0")/../.."
distro=${1:?usage: run.sh <distro>}
line=$(awk -v d="$distro" '$1 == d' test/e2e/images.txt)
[ -n "$line" ] || {
	echo "unknown distro: $distro" >&2
	exit 2
}
url=$(echo "$line" | awk '{print $2}')
sum=$(echo "$line" | awk '{print $3}')
case ${#sum} in
64) hash=sha256sum ;;
128) hash=sha512sum ;;
*)
	echo "bad checksum for $distro" >&2
	exit 2
	;;
esac
set -- dist/reboot-orchestrator_*_amd64.deb
[ $# -eq 1 ] && [ -f "$1" ] || {
	echo "want exactly one core amd64 .deb in dist/, found: $*" >&2
	exit 2
}
deb=$1

cache=test/e2e/cache
img=$cache/${url##*/}
mkdir -p "$cache"
if ! echo "$sum  $img" | $hash -c --status 2>/dev/null; then
	curl -fsSL -o "$img.part" "$url"
	echo "$sum  $img.part" | $hash -c -
	mv "$img.part" "$img"
fi

work=$(mktemp -d)
qemu=
cleanup() {
	[ -z "$qemu" ] || kill "$qemu" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT

qemu-img create -q -f qcow2 -F qcow2 -b "$PWD/$img" "$work/disk.qcow2" 10G
ssh-keygen -q -t ed25519 -N '' -f "$work/key"
cat >"$work/user-data" <<EOT
#cloud-config
ssh_pwauth: false
users:
  - name: e2e
    sudo: ALL=(ALL) NOPASSWD:ALL
    shell: /bin/bash
    ssh_authorized_keys:
      - $(cat "$work/key.pub")
EOT
printf 'instance-id: e2e-%s\nlocal-hostname: e2e-%s\n' "$distro" "$distro" >"$work/meta-data"
cloud-localds "$work/seed.img" "$work/user-data" "$work/meta-data"

qemu-system-x86_64 -enable-kvm -m 2048 -smp 2 -cpu host -display none \
	-drive file="$work/disk.qcow2",if=virtio \
	-drive file="$work/seed.img",if=virtio,format=raw \
	-nic user,model=virtio-net-pci,hostfwd=tcp:127.0.0.1:2222-:22 \
	-serial file:"$work/console.log" &
qemu=$!

E2E_SSH_PORT=2222 E2E_SSH_KEY="$work/key" E2E_DEB="$PWD/$deb" \
	go test -v -tags e2e ./test/e2e -run TestRebootLifecycle -timeout 20m || {
	echo "=== guest console" >&2
	tail -n 200 "$work/console.log" >&2
	exit 1
}
