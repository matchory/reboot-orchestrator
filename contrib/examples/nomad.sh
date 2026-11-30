#!/bin/sh
# Drains a Nomad client before a reboot and makes it eligible again after.
# Settings (from the hook's EnvironmentFile=): NOMAD_ADDR, NOMAD_TOKEN and the
# other variables of the nomad CLI; NOMAD_DRAIN_DEADLINE (default 25m), after
# which remaining allocations are stopped: keep it below the hook's TimeoutSec=,
# or the hook is killed before the deadline can act; WAIT_TIMEOUT, WAIT_POLL.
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
node_ready() { [ "$(nomad node status -self -t '{{.Status}}')" = ready ]; }

case "${1:-}" in
drain)
	eligibility=$(nomad node status -self -t '{{.SchedulingEligibility}}') ||
		finish 1 "cannot read this node's eligibility"
	if [ "$eligibility" = ineligible ]; then
		: >"$marker" || finish 1 "cannot write $marker"
		exit 0
	fi
	rm -f "$marker"
	# Blocks until the allocations have moved, or the deadline stopped them.
	nomad node drain -self -enable -yes -deadline "${NOMAD_DRAIN_DEADLINE:-25m}" ||
		finish 1 "nomad node drain failed"
	;;
restore)
	if after_boot; then wait_until "nomad agent not up" node_ready; fi
	# The marker stays: a restore may run twice, and the next drain clears it
	# once the operator has undrained the node.
	[ ! -e "$marker" ] || exit 0
	# Ends a drain still in progress and marks the node eligible; it also
	# succeeds when no drain is active, so the restore can run twice.
	nomad node drain -self -disable -yes || finish 1 "nomad node drain -disable failed"
	;;
*) finish 1 "usage: nomad.sh drain|restore" ;;
esac
