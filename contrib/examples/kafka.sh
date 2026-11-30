#!/bin/sh
# Kafka broker, precondition: no partition is under-replicated or under its
# min ISR, so taking this broker down loses no availability. Settings:
# KAFKA_BOOTSTRAP_SERVER (default localhost:9092); KAFKA_TOPICS, the command
# (default kafka-topics.sh, as on PATH); KAFKA_OPTS for its own settings.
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
topics=${KAFKA_TOPICS:-kafka-topics.sh}
server=${KAFKA_BOOTSTRAP_SERVER:-localhost:9092}

# count <flag>: how many partitions kafka-topics lists for the flag.
count() {
	out=$("$topics" --bootstrap-server "$server" --describe "$1") || finish 1 "cannot ask Kafka at $server"
	# grep -c prints 0 and exits 1 when nothing matches.
	printf '%s\n' "$out" | grep -c 'Partition:' || :
}

case "${1:-}" in
check)
	# count exits only its subshell on an error: pass its exit status on.
	n=$(count --under-replicated-partitions) || exit 1
	[ "$n" -eq 0 ] || finish 75 "$n under-replicated partitions"
	n=$(count --under-min-isr-partitions) || exit 1
	[ "$n" -eq 0 ] || finish 75 "$n partitions under min ISR"
	;;
*) finish 1 "usage: kafka.sh check" ;;
esac
