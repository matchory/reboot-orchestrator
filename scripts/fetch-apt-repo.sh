#!/bin/sh
# fetch-apt-repo.sh <out-dir>
# Unpacks the signed apt repository of the newest published Release that has
# one (its apt-repository.tar.gz) into <out-dir>, for the Pages deploy, which
# never holds the signing key. With no such Release, it leaves <out-dir>
# absent and exits 0: the site deploys without /apt/. Needs gh, with GH_TOKEN
# or GITHUB_TOKEN in CI.
set -eu
[ $# -eq 1 ] || { echo "usage: $0 <out-dir>" >&2; exit 2; }
out=$1
asset=apt-repository.tar.gz

tags=$(gh release list --exclude-drafts --limit 20 --json tagName --jq '.[].tagName')
for tag in $tags; do
	# Read first: in a pipe, a failing gh would read as "no archive".
	names=$(gh release view "$tag" --json assets --jq '.assets[].name')
	if printf '%s\n' "$names" | grep -qx "$asset"; then
		tmp=$(mktemp -d)
		trap 'rm -rf "$tmp"' EXIT
		gh release download "$tag" --pattern "$asset" --dir "$tmp"
		mkdir -p "$out"
		tar -xzf "$tmp/$asset" -C "$out"
		echo "apt repository from $tag"
		exit 0
	fi
done
echo "no release has $asset; deploying without the apt repository"
