#!/bin/sh
# Tests fetch-apt-repo.sh against a fake gh. Run from the repository root.
set -eu
script=$(cd "$(dirname "$0")" && pwd)/fetch-apt-repo.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fail() { echo "FAIL: $1" >&2; exit 1; }

# The fake gh answers from $work/releases: one line per release, newest
# first, "<tag> <asset>..."; GH_FAIL makes every call fail.
mkdir -p "$work/bin"
cat >"$work/bin/gh" <<'GH'
#!/bin/sh
[ -z "${GH_FAIL:-}" ] || { echo "gh: HTTP 502" >&2; exit 1; }
case "$1 $2" in
"release list") cut -d' ' -f1 "$FAKE/releases" 2>/dev/null ;;
"release view") [ -z "${GH_FAIL_VIEW:-}" ] || { echo "gh: HTTP 502" >&2; exit 1; }
	grep "^$3 " "$FAKE/releases" | cut -d' ' -f2- | tr ' ' '\n' ;;
"release download")
	tag=$3; shift 3
	while [ $# -gt 0 ]; do case $1 in -D | --dir) dir=$2; shift 2 ;; *) shift ;; esac; done
	cp "$FAKE/$tag.tar.gz" "$dir/apt-repository.tar.gz" ;;
*) echo "unexpected: $*" >&2; exit 2 ;;
esac
GH
chmod 755 "$work/bin/gh"
export PATH="$work/bin:$PATH" FAKE="$work"

# An archive holding a minimal signed-repo layout.
mkdir -p "$work/src/dists/stable"
echo signed >"$work/src/dists/stable/InRelease"
tar -C "$work/src" -czf "$work/v0.2.0.tar.gz" .

# No release at all: nothing to add, and no error.
: >"$work/releases"
sh "$script" "$work/out1" || fail "no release: exit $?"
[ ! -e "$work/out1" ] || fail "no release: created the output directory"

# The newest release with the archive is used; one without it is skipped.
printf 'v0.3.0 checksums.txt\nv0.2.0 apt-repository.tar.gz checksums.txt\n' >"$work/releases"
sh "$script" "$work/out2" || fail "with release: exit $?"
[ "$(cat "$work/out2/dists/stable/InRelease")" = signed ] || fail "with release: archive not unpacked"

# gh failing is an error, not "no release".
if GH_FAIL=1 sh "$script" "$work/out3"; then fail "gh failure: exit 0"; fi

# A failure reading one release must not pass for "no archive": deploying
# without /apt/ would take the repository off the site.
if GH_FAIL_VIEW=1 sh "$script" "$work/out4"; then fail "view failure: exit 0"; fi

echo "fetch-apt-repo.sh: ok"
