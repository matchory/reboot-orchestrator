#!/bin/sh
# etcd member, precondition: every member healthy, and enough voting members
# that the cluster keeps quorum without this one. Needs jq. Settings:
# ETCDCTL_ENDPOINTS, ETCDCTL_CACERT and the other variables of etcdctl.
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
case "${1:-}" in
check)
	members=$(etcdctl member list -w json) || finish 1 "cannot list etcd members"
	voting=$(printf '%s' "$members" | jq '[.members[] | select(.isLearner != true)] | length') ||
		finish 1 "unexpected answer from etcdctl member list"
	# Quorum is a majority: with fewer than 3 voting members, one down is too many.
	[ "$voting" -ge 3 ] || finish 1 "etcd has $voting voting members: without this one it loses quorum"
	# etcdctl exits non-zero when an endpoint is unhealthy, and still prints them all.
	health=$(etcdctl endpoint health --cluster -w json)
	# An answer per member, or the check can't tell: an empty answer is no pass.
	answered=$(printf '%s' "$health" | jq -e 'if type == "array" then length else error end') ||
		finish 1 "cannot read etcd health"
	[ "$answered" -ge "$voting" ] || finish 1 "etcd health answered for $answered of $voting members"
	bad=$(printf '%s' "$health" | jq -r '.[] | select(.health != true) | .endpoint') ||
		finish 1 "cannot read etcd health"
	[ -z "$bad" ] || finish 75 "etcd endpoints unhealthy: $(printf '%s' "$bad" | tr '\n' ' ')"
	;;
*) finish 1 "usage: etcd.sh check" ;;
esac
