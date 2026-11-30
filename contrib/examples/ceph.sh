#!/bin/sh
# Ceph OSD host. check: the cluster is HEALTH_OK. drain: set noout, so the
# cluster doesn't rebalance while this host's OSDs are down. restore: unset it
# and wait for HEALTH_OK. noout is cluster-wide: give the cluster's hosts one
# fleet lock group with one slot. Settings: CEPH_ARGS for the ceph CLI;
# WAIT_TIMEOUT (also how long to wait for HEALTH_OK), WAIT_POLL.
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
health_ok() {
	case "$(ceph health)" in HEALTH_OK*) return 0 ;; esac
	return 1
}

case "${1:-}" in
check)
	health=$(ceph health) || finish 1 "cannot read ceph health"
	case $health in
	HEALTH_OK*) exit 0 ;;
	*) finish 75 "ceph is $(printf '%s\n' "$health" | head -n 1)" ;;
	esac
	;;
drain)
	dump=$(ceph osd dump) || finish 1 "cannot read the osd map"
	if printf '%s\n' "$dump" | grep -Eq '^flags[[:space:]].*noout'; then
		: >"$marker" || finish 1 "cannot write $marker"
		exit 0
	fi
	rm -f "$marker"
	ceph osd set noout || finish 1 "ceph osd set noout failed"
	;;
restore)
	if after_boot; then wait_until "ceph cluster not up" ceph health; fi
	# The marker stays: a restore may run twice, and the next drain clears it
	# once the operator has undrained the node.
	[ ! -e "$marker" ] || exit 0
	ceph osd unset noout || finish 1 "ceph osd unset noout failed"
	wait_until "ceph not HEALTH_OK" health_ok
	;;
*) finish 1 "usage: ceph.sh check|drain|restore" ;;
esac
