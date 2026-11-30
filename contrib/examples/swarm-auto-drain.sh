#!/bin/sh
# Drain or restore this Docker Swarm node through a swarm-auto-drain
# coordinator. Settings (from the hook's EnvironmentFile): SWARM_AUTO_DRAIN_URL.
# Needs curl.
set -eu

finish() {
	rc=$1
	shift
	printf '%s\n' "$*" >&2
	if [ -n "${REBOOT_ORCHESTRATOR_REASON_FILE:-}" ]; then
		printf '%s\n' "$*" >"$REBOOT_ORCHESTRATOR_REASON_FILE"
	fi
	exit "$rc"
}

[ -n "${SWARM_AUTO_DRAIN_URL:-}" ] || finish 1 "SWARM_AUTO_DRAIN_URL is not set"
case "$SWARM_AUTO_DRAIN_URL" in
*[[:cntrl:]]*) finish 1 "SWARM_AUTO_DRAIN_URL contains a control character" ;;
esac
base=${SWARM_AUTO_DRAIN_URL%/}

# The URL, userinfo included, goes to curl on stdin: argv is world-readable in
# /proc. Quotes and backslashes are escaped for the config syntax. curl exits
# non-zero on transport errors; the status is then 000.
post() {
	url=$(printf '%s' "$base$2" | sed 's/\\/\\\\/g; s/"/\\"/g')
	printf 'url = "%s"\n' "$url" |
		curl --config - -s -o /dev/null -w '%{http_code}' -X POST --max-time "$1" || true
}

case "${1:-}" in
drain)
	code=$(post 600 /acquire)
	case "$code" in
	200) exit 0 ;;
	409) finish 75 "no free reboot slot" ;;
	503) finish 75 "manager quorum would break, or this node is not a manager" ;;
	*) finish 1 "swarm-auto-drain: acquire failed with HTTP status $code" ;;
	esac
	;;
restore)
	# 200 covers released true and false: a node drained by hand holds no slot
	# and stays drained.
	code=$(post 60 /release)
	[ "$code" = 200 ] || finish 1 "swarm-auto-drain: release failed with HTTP status $code"
	;;
*)
	finish 1 "usage: swarm-auto-drain.sh drain|restore"
	;;
esac
