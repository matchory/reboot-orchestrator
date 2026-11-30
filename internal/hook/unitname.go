package hook

import (
	"fmt"
	"strings"
)

// TransientUnitName returns the name of the transient service running a hook
// command; the hook name is escaped like systemd-escape does, so distinct
// hooks never collide.
func TransientUnitName(phase Phase, action, hookName string) string {
	return fmt.Sprintf("%s%s-%s.service", transientPrefix(phase), action, escape(strings.TrimSuffix(hookName, ".hook")))
}

// IsTransientUnit reports whether unit is named like a transient service of a
// phase that runs hook commands.
func IsTransientUnit(unit string) bool {
	for _, ph := range []Phase{Precondition, Drain, Health} {
		if strings.HasPrefix(unit, transientPrefix(ph)) {
			return true
		}
	}
	return false
}

func transientPrefix(phase Phase) string {
	return "reboot-orchestrator-" + string(phase) + "-"
}

func escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '/':
			b.WriteByte('-')
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == ':', c == '_', c == '.' && i > 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, `\x%02x`, c)
		}
	}
	return b.String()
}
