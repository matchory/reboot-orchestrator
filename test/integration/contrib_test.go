//go:build integration

package integration

import (
	"errors"
	"os/exec"
	"testing"
)

// run.sh installs the contrib helpers next to the core binary.
func TestLoggedInUsersNoSessions(t *testing.T) {
	out, err := exec.Command("/usr/libexec/reboot-orchestrator/logged-in-users").CombinedOutput()
	if err != nil {
		var ee *exec.ExitError
		code := -1
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		t.Fatalf("exit %d: %s", code, out)
	}
}
