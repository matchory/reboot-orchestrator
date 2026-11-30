#!/bin/sh
# A drain hook to copy: drain moves work off the host before a reboot,
# restore puts it back. Replace the four service_* functions with your
# service's commands; keep the rest.
#
#   ExecStart=/usr/local/libexec/skeleton drain
#   ExecRestore=/usr/local/libexec/skeleton restore
#
# Settings (from the hook's EnvironmentFile=):
#   SKELETON_SERVICE     the command the service_* functions call (example only)
#   SKELETON_UP_TIMEOUT  seconds restore waits for the service (default 300)
#   SKELETON_POLL        seconds between checks (default 5)
#
# Exit 0: done. Exit 75: not now, the run retries later. Anything else: failed.
set -u

service_is_drained() { "$SKELETON_SERVICE" is-drained; }
service_drain() { "$SKELETON_SERVICE" drain; }
service_undrain() { "$SKELETON_SERVICE" undrain; }
service_is_up() { "$SKELETON_SERVICE" is-up; }

# finish <code> <reason>: the reason's first line becomes the run's reason.
finish() {
	printf '%s\n' "$2" >&2
	if [ -n "${REBOOT_ORCHESTRATOR_REASON_FILE:-}" ]; then
		printf '%s\n' "$2" >"$REBOOT_ORCHESTRATOR_REASON_FILE"
	fi
	exit "$1"
}

# $STATE_DIRECTORY survives the reboot; it is this hook's own.
marker="${STATE_DIRECTORY:?}/already-drained"

case "${1:-}" in
drain)
	# Someone drained the service by hand: remember it, so restore leaves
	# it drained, and change nothing.
	if service_is_drained; then
		: >"$marker" || finish 1 "cannot write $marker"
		exit 0
	fi
	rm -f "$marker"
	service_drain
	rc=$?
	case $rc in
	0) exit 0 ;;
	75) finish 75 "service is busy; try again later" ;;
	*) finish 1 "drain failed with exit code $rc" ;;
	esac
	;;
restore)
	# A restore must be safe to run twice, and after a drain that did
	# nothing or failed halfway.
	#
	# After an aborted attempt (REBOOT_ORCHESTRATOR_RESTORE=aborted) the
	# host never went down, so the service is running. After the reboot
	# (after-boot) the restore runs early in boot: wait for the service.
	if [ "${REBOOT_ORCHESTRATOR_RESTORE:-after-boot}" = after-boot ]; then
		deadline=$(($(date +%s) + ${SKELETON_UP_TIMEOUT:-300}))
		until service_is_up; do
			[ "$(date +%s)" -lt "$deadline" ] ||
				finish 1 "service not up after ${SKELETON_UP_TIMEOUT:-300}s"
			sleep "${SKELETON_POLL:-5}"
		done
	fi
	# The marker stays: a restore may run twice, and the next drain clears it
	# once the operator has undrained the service.
	[ ! -e "$marker" ] || exit 0
	service_undrain || finish 1 "undrain failed with exit code $?"
	;;
*)
	finish 1 "usage: skeleton drain|restore"
	;;
esac
