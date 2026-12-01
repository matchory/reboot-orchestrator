#!/bin/sh
# Patroni member, through its REST API. check: every member runs or streams,
# no replica lags more than PATRONI_MAX_LAG bytes (default 1048576). drain: if
# this member leads, switch the leader away and wait. restore: wait until the
# member runs and, as a replica, streams. Needs curl and jq.
# Settings: PATRONI_URL (default http://127.0.0.1:8008); WAIT_TIMEOUT,
# WAIT_POLL. A REST API that requires authentication needs that added to curl.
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

url=${PATRONI_URL:-http://127.0.0.1:8008}
get() { curl -fsS --max-time 10 "$url$1"; }

not_leader() {
	role=$(get /patroni | jq -r .role) || return 1
	[ -n "$role" ] && [ "$role" != primary ] && [ "$role" != master ] && [ "$role" != standby_leader ]
}

member_up() {
	get /patroni | jq -e '.state == "running" and (.role == "primary" or .role == "master" or .replication_state == "streaming")'
}

case "${1:-}" in
check)
	cluster=$(get /cluster) || finish 1 "cannot read the Patroni cluster from $url"
	# During a failover there is no leader yet: not the moment to take a member away.
	printf '%s' "$cluster" | jq -e 'any(.members[]; .role == "leader" or .role == "standby_leader")' >/dev/null ||
		finish 75 "patroni cluster has no leader"
	bad=$(printf '%s' "$cluster" | jq -r --argjson max "${PATRONI_MAX_LAG:-1048576}" '
		.members[]
		| select((.state != "running" and .state != "streaming")
			or ((.lag // 0) | if type == "number" then . > $max else true end))
		| "\(.name) (\(.state), lag \(.lag // 0))"') || finish 1 "unexpected answer from $url/cluster"
	[ -z "$bad" ] || finish 75 "patroni members not ready: $(printf '%s' "$bad" | tr '\n' ' ')"
	;;
drain)
	me=$(get /patroni) || finish 1 "cannot read this member from $url"
	role=$(printf '%s' "$me" | jq -r .role)
	case $role in
	primary | master | standby_leader) ;;
	*) exit 0 ;;
	esac
	name=$(printf '%s' "$me" | jq -r .patroni.name)
	code=$(curl -sS --max-time 60 -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' \
		-d "{\"leader\":\"$name\"}" "$url/switchover") || {
		# 28: no answer in time. Patroni may still be switching over; the next
		# run finds this member a replica, or the switchover refused.
		[ $? -eq 28 ] && finish 75 "switchover not answered within 60s"
		finish 1 "cannot reach $url"
	}
	# Refused: no healthy candidate right now, or a switchover is running.
	[ "$code" = 200 ] || finish 75 "switchover refused (HTTP $code)"
	wait_until "$name still leads" not_leader
	;;
restore)
	# The leader stays where the switchover put it. Wait for the member also
	# after an aborted attempt: the runner may have just restarted it.
	wait_until "patroni member not up" member_up
	;;
*) finish 1 "usage: patroni.sh check|drain|restore" ;;
esac
