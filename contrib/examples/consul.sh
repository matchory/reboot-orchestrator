#!/bin/sh
# Puts a Consul agent into maintenance mode before a reboot, so services on it
# leave the catalog, and takes it out after. Settings: CONSUL_HTTP_ADDR,
# CONSUL_HTTP_TOKEN and the other variables of the consul CLI; WAIT_TIMEOUT,
# WAIT_POLL.
set -u

# finish <code> <reason>: the reason becomes the run's reason.
finish() {
	printf '%s\n' "$2" >&2
	[ -z "${REBOOT_ORCHESTRATOR_REASON_FILE:-}" ] || printf '%s\n' "$2" >"$REBOOT_ORCHESTRATOR_REASON_FILE"
	exit "$1"
}

# wait_until <reason> <command...>: retry the command every WAIT_POLL seconds
# (default 5) until it succeeds; after WAIT_TIMEOUT seconds (default 300), fail.
wait_until() {
	reason=$1
	shift
	deadline=$(($(date +%s) + ${WAIT_TIMEOUT:-300}))
	until "$@" >/dev/null 2>&1; do
		[ "$(date +%s)" -lt "$deadline" ] || finish 1 "$reason after ${WAIT_TIMEOUT:-300}s"
		sleep "${WAIT_POLL:-5}"
	done
}

# After an aborted attempt the host never went down: nothing to wait for.
after_boot() { [ "${REBOOT_ORCHESTRATOR_RESTORE:-after-boot}" = after-boot ]; }

# Present when an operator had drained the node before the drain: the restore
# then leaves it drained.
marker="${STATE_DIRECTORY:?}/already-drained"
case "${1:-}" in
drain)
	maint=$(consul maint) || finish 1 "cannot read this node's maintenance mode"
	if printf '%s\n' "$maint" | grep -q '^Node:'; then
		: >"$marker" || finish 1 "cannot write $marker"
		exit 0
	fi
	rm -f "$marker"
	consul maint -enable -reason reboot-orchestrator || finish 1 "consul maint -enable failed"
	;;
restore)
	if after_boot; then wait_until "consul agent not up" consul members; fi
	# The marker stays: a restore may run twice, and the next drain clears it
	# once the operator has undrained the node.
	[ ! -e "$marker" ] || exit 0
	consul maint -disable || finish 1 "consul maint -disable failed"
	;;
*) finish 1 "usage: consul.sh drain|restore" ;;
esac
