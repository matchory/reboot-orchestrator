#!/bin/sh
# Kafka broker, precondition: no partition is under-replicated or under its
# min ISR, so taking this broker down costs no more than the broker's own
# replicas. A topic whose replication factor equals its min.insync.replicas
# still refuses acks=all writes while the broker is down. Settings:
# KAFKA_BOOTSTRAP_SERVER (default localhost:9092); KAFKA_TOPICS, the command
# (default kafka-topics.sh, as on PATH); KAFKA_OPTS for its own settings.
set -u

# finish <code> <reason>: the reason becomes the run's reason.
finish() {
	printf '%s\n' "$2" >&2
	[ -z "${REBOOT_ORCHESTRATOR_REASON_FILE:-}" ] || printf '%s\n' "$2" >"$REBOOT_ORCHESTRATOR_REASON_FILE"
	exit "$1"
}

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
