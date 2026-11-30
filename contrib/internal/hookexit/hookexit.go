// Package hookexit holds what every contrib hook shares: the exit codes and
// the way a reason reaches the orchestrator.
package hookexit

import (
	"fmt"
	"io"
	"time"

	"github.com/matchory/reboot-orchestrator/internal/duration"
	"github.com/matchory/reboot-orchestrator/internal/hookexec"
)

const Pass, TempFail, Fail = 0, 75, 1

// Finish reports reason on stderr and in the reason file, if any, and returns
// code. A reason file that cannot be written does not change the code.
func Finish(code int, reason string, getenv func(string) string, stderr io.Writer) int {
	if reason == "" {
		return code
	}
	fmt.Fprintln(stderr, reason)
	if f := getenv("REBOOT_ORCHESTRATOR_REASON_FILE"); f != "" {
		if err := hookexec.WriteReason(f, reason); err != nil {
			fmt.Fprintf(stderr, "writing the reason file: %v\n", err)
		}
	}
	return code
}

// EnvDuration reads a systemd time span from the variable name, def when it
// is unset or empty. Zero and negative spans are rejected.
func EnvDuration(getenv func(string) string, name string, def time.Duration) (time.Duration, error) {
	v := getenv(name)
	if v == "" {
		return def, nil
	}
	d, err := duration.Parse(v)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("%q must be positive", v)
	}
	return d, nil
}
