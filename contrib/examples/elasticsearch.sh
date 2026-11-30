#!/bin/sh
# Drain or restore one Elasticsearch node around a reboot. Needs curl and jq.
# Settings (from the hook's EnvironmentFile):
#   ES_URL            this node's URL; userinfo is allowed and never printed
#   REQUIRE_REPLICAS  1 (default) defers while any index has no replica; 0 skips that
#   ES_NODE_NAME      this node's name in the cluster (default: hostname)
# Give the cluster's nodes one fleet lock group with one slot, so a second node
# cannot drain while the first still recovers.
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

[ -n "${ES_URL:-}" ] || finish 1 "ES_URL is not set"
[ -n "${STATE_DIRECTORY:-}" ] || finish 1 "STATE_DIRECTORY is not set"
base=${ES_URL%/}

# scheme://host[:port] only; credentials must not reach logs or reasons.
where=${base#*://}
where=${where##*@}
where="${base%%://*}://${where%%/*}"

es() {
	t=$1
	shift
	path=$1
	shift
	curl -sf --max-time "$t" "$@" "$base$path"
}

json='Content-Type: application/json'
setting='cluster.routing.allocation.enable'
marker="${STATE_DIRECTORY%/}/allocation-restricted"

case "${1:-}" in
drain)
	# Record a restriction that was already there before anything can defer, so
	# the restore that follows even a deferred drain leaves it alone.
	settings=$(es 30 '/_cluster/settings?flat_settings=true') ||
		finish 1 "cannot read cluster settings from $where"
	current=$(printf '%s' "$settings" |
		jq -r --arg k "$setting" '.persistent[$k] // .transient[$k] // "all"') ||
		finish 1 "unexpected cluster settings response from $where"
	restricted=0
	if [ "$current" != all ]; then
		restricted=1
		mkdir -p "$STATE_DIRECTORY" || finish 1 "cannot create $STATE_DIRECTORY"
		: >"$marker" || finish 1 "cannot write $marker"
	fi

	health=$(es 30 /_cluster/health) || finish 1 "cannot read cluster health from $where"
	status=$(printf '%s' "$health" | jq -r '.status // "unknown"') ||
		finish 1 "unexpected cluster health response from $where"
	[ "$status" = green ] || finish 75 "cluster is $status, not green"
	busy=$(printf '%s' "$health" |
		jq -r '(.relocating_shards // 0) + (.initializing_shards // 0)') ||
		finish 1 "unexpected cluster health response from $where"
	[ "$busy" = 0 ] || finish 75 "cluster is moving shards"

	if [ "${REQUIRE_REPLICAS:-1}" != 0 ]; then
		indices=$(es 30 '/_cat/indices?h=index,rep&format=json&expand_wildcards=open,closed') ||
			finish 1 "cannot list indices from $where"
		bare=$(printf '%s' "$indices" |
			jq -r '[.[] | select((.rep | tostring) == "0") | .index] | join(" ")') ||
			finish 1 "unexpected index listing from $where"
		[ -z "$bare" ] || finish 75 "no replica for: $bare"
	fi

	if [ "$restricted" = 0 ]; then
		es 30 /_cluster/settings -o /dev/null -X PUT -H "$json" \
			-d "{\"persistent\":{\"$setting\":\"primaries\"}}" ||
			finish 1 "cannot restrict shard allocation on $where"
	fi
	es 600 /_flush -o /dev/null -X POST || finish 1 "flush failed on $where"
	;;
restore)
	node=${ES_NODE_NAME:-$(hostname)}
	i=0
	until names=$(es 10 '/_cat/nodes?h=name&format=json' 2>/dev/null) &&
		printf '%s' "$names" | jq -e --arg n "$node" 'any(.[]; .name == $n)' >/dev/null 2>&1; do
		i=$((i + 1))
		[ "$i" -lt 60 ] || finish 1 "node $node has not rejoined the cluster after 5 minutes"
		sleep 5
	done

	if [ ! -e "$marker" ]; then
		es 30 /_cluster/settings -o /dev/null -X PUT -H "$json" \
			-d "{\"persistent\":{\"$setting\":null}}" ||
			finish 1 "cannot reset shard allocation on $where"
	fi
	waited=$(es 330 '/_cluster/health?wait_for_status=yellow&timeout=5m') ||
		finish 1 "cannot read cluster health from $where"
	printf '%s' "$waited" | jq -e '.timed_out == false' >/dev/null ||
		finish 1 "cluster did not reach yellow within 5 minutes"
	rm -f "$marker"
	;;
*)
	finish 1 "usage: elasticsearch.sh drain|restore"
	;;
esac
