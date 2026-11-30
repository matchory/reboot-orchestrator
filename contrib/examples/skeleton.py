#!/usr/bin/env python3
"""A drain hook to copy: drain moves work off the host before a reboot,
restore puts it back. Replace the four service_* functions with your
service's commands; keep the rest. Standard library only.

    ExecStart=/usr/local/libexec/skeleton drain
    ExecRestore=/usr/local/libexec/skeleton restore

Settings (from the hook's EnvironmentFile=):
    SKELETON_SERVICE     the command the service_* functions call (example only)
    SKELETON_UP_TIMEOUT  seconds restore waits for the service (default 300)
    SKELETON_POLL        seconds between checks (default 5)

Exit 0: done. Exit 75 (os.EX_TEMPFAIL): not now, the run retries later.
Anything else: failed. An uncaught exception exits 1, which fails safe.
"""
import os
import subprocess
import sys
import time
from pathlib import Path


def service(*args):
    return subprocess.run([os.environ["SKELETON_SERVICE"], *args]).returncode


def service_is_drained():
    return service("is-drained") == 0


def service_drain():
    return service("drain")


def service_undrain():
    return service("undrain")


def service_is_up():
    return service("is-up") == 0


def finish(code, reason):
    """The reason's first line becomes the run's reason."""
    print(reason, file=sys.stderr)
    reason_file = os.environ.get("REBOOT_ORCHESTRATOR_REASON_FILE")
    if reason_file:
        try:
            Path(reason_file).write_text(reason + "\n")
        except OSError as e:
            # The exit code matters more than the reason: keep it.
            print(f"writing the reason file: {e}", file=sys.stderr)
    sys.exit(code)


def drain(marker):
    # Someone drained the service by hand: remember it, so restore leaves it
    # drained, and change nothing.
    if service_is_drained():
        marker.touch()
        return
    marker.unlink(missing_ok=True)
    rc = service_drain()
    if rc == os.EX_TEMPFAIL:
        finish(os.EX_TEMPFAIL, "service is busy; try again later")
    if rc != 0:
        finish(1, f"drain failed with exit code {rc}")


def restore(marker):
    # A restore must be safe to run twice, and after a drain that did nothing
    # or failed halfway.
    #
    # After an aborted attempt (REBOOT_ORCHESTRATOR_RESTORE=aborted) the host
    # never went down, so the service is running. After the reboot
    # (after-boot) the restore runs early in boot: wait for the service.
    if os.environ.get("REBOOT_ORCHESTRATOR_RESTORE", "after-boot") == "after-boot":
        timeout = float(os.environ.get("SKELETON_UP_TIMEOUT", "300"))
        poll = float(os.environ.get("SKELETON_POLL", "5"))
        deadline = time.monotonic() + timeout
        while not service_is_up():
            if time.monotonic() >= deadline:
                finish(1, f"service not up after {timeout:g}s")
            time.sleep(poll)
    # The marker stays: a restore may run twice, and the next drain clears it
    # once the operator has undrained the service.
    if marker.exists():
        return
    rc = service_undrain()
    if rc != 0:
        finish(1, f"undrain failed with exit code {rc}")


def main():
    # $STATE_DIRECTORY survives the reboot; it is this hook's own.
    marker = Path(os.environ["STATE_DIRECTORY"]) / "already-drained"
    action = sys.argv[1] if len(sys.argv) == 2 else ""
    if action == "drain":
        drain(marker)
    elif action == "restore":
        restore(marker)
    else:
        finish(1, "usage: skeleton drain|restore")


if __name__ == "__main__":
    main()
