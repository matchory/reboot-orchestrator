#!/bin/sh
# Puts a Pacemaker node into standby before a reboot, so its resources move,
# and back after. Settings: PCS_WAIT, seconds pcs waits for resources to move
# (default 600); WAIT_TIMEOUT, WAIT_POLL.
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
	standby=$(crm_standby --query --quiet) || finish 1 "cannot read this node's standby state"
	# Pacemaker reads on, true, yes and 1 alike.
	case $standby in
	on | true | yes | 1)
		: >"$marker" || finish 1 "cannot write $marker"
		exit 0
		;;
	esac
	rm -f "$marker"
	pcs node standby --wait="${PCS_WAIT:-600}" || finish 1 "pcs node standby failed"
	;;
restore)
	if after_boot; then wait_until "pacemaker not up" crm_mon -1; fi
	# The marker stays: a restore may run twice, and the next drain clears it
	# once the operator has undrained the node.
	[ ! -e "$marker" ] || exit 0
	pcs node unstandby --wait="${PCS_WAIT:-600}" || finish 1 "pcs node unstandby failed"
	;;
*) finish 1 "usage: pacemaker.sh drain|restore" ;;
esac
