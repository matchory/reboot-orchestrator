#!/bin/sh
# build-apt-repo.sh <debs-dir> <out-dir> <gpg-key-id>
# Builds a signed apt repository (suite "stable", component "main") in <out-dir>
# from the .deb files in <debs-dir>.
set -eu

[ $# -eq 3 ] || { echo "usage: $0 <debs-dir> <out-dir> <gpg-key-id>" >&2; exit 2; }
debs=$1
out=$2
key=$3

for tool in apt-ftparchive gpg gzip; do
	command -v "$tool" >/dev/null || { echo "$0: $tool not found" >&2; exit 1; }
done
set -- "$debs"/*.deb
[ -e "$1" ] || { echo "$0: no .deb files in $debs" >&2; exit 1; }

mkdir -p "$out/pool/main"
cp "$@" "$out/pool/main/"
cd "$out"

for arch in amd64 arm64; do
	dir=dists/stable/main/binary-$arch
	mkdir -p "$dir"
	apt-ftparchive --arch "$arch" packages pool/main >"$dir/Packages"
	gzip -9nc "$dir/Packages" >"$dir/Packages.gz"
done

apt-ftparchive \
	-o APT::FTPArchive::Release::Origin=reboot-orchestrator \
	-o APT::FTPArchive::Release::Label=reboot-orchestrator \
	-o APT::FTPArchive::Release::Suite=stable \
	-o APT::FTPArchive::Release::Codename=stable \
	-o APT::FTPArchive::Release::Components=main \
	-o "APT::FTPArchive::Release::Architectures=amd64 arm64" \
	release dists/stable >dists/stable/Release

rm -f dists/stable/InRelease dists/stable/Release.gpg
gpg --batch --yes --local-user "$key" --clearsign -o dists/stable/InRelease dists/stable/Release
gpg --batch --yes --local-user "$key" -abs -o dists/stable/Release.gpg dists/stable/Release
gpg --batch --yes --export -o reboot-orchestrator-archive-keyring.gpg "$key"
