package hook

import (
	"fmt"
	"strings"
)

// TransientUnitName returns the name of the transient service running a hook
// command; the hook name is escaped like systemd-escape does, so distinct
// hooks never collide.
func TransientUnitName(phase Phase, action, hookName string) string {
	return fmt.Sprintf("reboot-orchestrator-%s-%s-%s.service", phase, action, escape(strings.TrimSuffix(hookName, ".hook")))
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
