#!/bin/sh
# Error paths of build-apt-repo.sh: each must fail and say why.
# Needs apt-ftparchive and gpg.
set -eu
script=$(dirname "$0")/build-apt-repo.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
GNUPGHOME=$tmp/gnupg
export GNUPGHOME
mkdir -m 700 "$GNUPGHOME" "$tmp/empty" "$tmp/debs"
touch "$tmp/debs/x.deb"

fails=0
expect_failure() {
	name=$1
	shift
	if "$@" >"$tmp/out" 2>&1; then
		echo "FAIL $name: exited 0" >&2
		fails=$((fails + 1))
	else
		echo "ok   $name"
	fi
}

expect_failure "missing debs dir" sh "$script" "$tmp/nope" "$tmp/o1" none
expect_failure "empty debs dir" sh "$script" "$tmp/empty" "$tmp/o2" none
expect_failure "key that cannot sign" sh "$script" "$tmp/debs" "$tmp/o3" 0000000000000000000000000000000000000000
expect_failure "wrong argument count" sh "$script" "$tmp/debs"
[ "$fails" -eq 0 ]
