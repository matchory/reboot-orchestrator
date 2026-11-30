#!/bin/sh
# Drain or restore one Elasticsearch node around a reboot. Needs curl and jq.
# Settings (from the hook's EnvironmentFile):
#   ES_URL            this node's URL; userinfo is allowed and never printed
#   REQUIRE_REPLICAS  1 (default) defers while any index has no replica; 0 skips that
#   ES_NODE_NAME      this node's name in the cluster (default: hostname)
#   ES_POLL_INTERVAL, ES_REJOIN_TIMEOUT  seconds between rejoin checks (5) and how long to wait (300)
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
case "$ES_URL" in
*[[:cntrl:]]*) finish 1 "ES_URL contains a control character" ;;
*://*) ;;
*) finish 1 "ES_URL needs a scheme (http:// or https://)" ;;
esac
[ -n "${STATE_DIRECTORY:-}" ] || finish 1 "STATE_DIRECTORY is not set"
base=${ES_URL%/}

# scheme://host[:port] only; credentials must not reach logs or reasons.
where=${base#*://}
where=${where##*@}
where="${base%%://*}://${where%%/*}"

# The URL, userinfo included, goes to curl on stdin: argv is world-readable in
# /proc. printf is a shell builtin, so it never shows up there either. Quotes
# and backslashes are escaped for the config syntax.
es() {
	t=$1
	shift
	path=$1
	shift
	url=$(printf '%s' "$base$path" | sed 's/\\/\\\\/g; s/"/\\"/g')
	printf 'url = "%s"\n' "$url" | curl --config - -sf --max-time "$t" "$@"
}

json='Content-Type: application/json'
setting='cluster.routing.allocation.enable'
# Present while this hook's own allocation restriction may be in force.
marker="${STATE_DIRECTORY%/}/allocation-set-by-drain"

case "${1:-}" in
drain)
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

	settings=$(es 30 '/_cluster/settings?flat_settings=true') ||
		finish 1 "cannot read cluster settings from $where"
	current=$(printf '%s' "$settings" |
		jq -r --arg k "$setting" '.transient[$k] // .persistent[$k] // "all"') ||
		finish 1 "unexpected cluster settings response from $where"
	# With the marker, a restriction is ours from an earlier cycle. Without it,
	# a restriction is the operator's and stays untouched.
	if [ -e "$marker" ] || [ "$current" = all ]; then
		mkdir -p "$STATE_DIRECTORY" || finish 1 "cannot create $STATE_DIRECTORY"
		: >"$marker" || finish 1 "cannot write $marker"
		es 30 /_cluster/settings -o /dev/null -X PUT -H "$json" \
			-d "{\"persistent\":{\"$setting\":\"primaries\"}}" ||
			finish 1 "cannot restrict shard allocation on $where"
	fi
	es 600 /_flush -o /dev/null -X POST || finish 1 "flush failed on $where"
	;;
restore)
	node=${ES_NODE_NAME:-$(hostname)}
	case "${ES_POLL_INTERVAL:-5}" in
	*[!0-9]* | 0*) finish 1 "ES_POLL_INTERVAL must be a positive integer" ;;
	esac
	case "${ES_REJOIN_TIMEOUT:-300}" in
	*[!0-9]* | 0*) finish 1 "ES_REJOIN_TIMEOUT must be a positive integer" ;;
	esac
	interval=${ES_POLL_INTERVAL:-5}
	attempts=$((${ES_REJOIN_TIMEOUT:-300} / interval))
	i=0
	until names=$(es 10 '/_cat/nodes?h=name&format=json' 2>/dev/null) &&
		printf '%s' "$names" | jq -e --arg n "$node" 'any(.[]; .name == $n)' >/dev/null 2>&1; do
		i=$((i + 1))
		[ "$i" -lt "$attempts" ] || finish 1 "node $node has not rejoined the cluster after ${ES_REJOIN_TIMEOUT:-300} seconds"
		sleep "$interval"
	done

	[ -e "$marker" ] || exit 0
	es 30 /_cluster/settings -o /dev/null -X PUT -H "$json" \
		-d "{\"persistent\":{\"$setting\":null}}" ||
		finish 1 "cannot reset shard allocation on $where"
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
