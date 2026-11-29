package sysd

import "testing"

func TestBlocksShutdown(t *testing.T) {
	for _, c := range []struct {
		what, mode string
		want       bool
	}{
		{"shutdown:sleep", "block", true},
		{"shutdown", "block-weak", true},
		{"shutdown", "delay", false},
		{"sleep", "block", false},
	} {
		if got := BlocksShutdown(Inhibitor{What: c.what, Mode: c.mode}); got != c.want {
			t.Errorf("BlocksShutdown(%q, %q) = %v, want %v", c.what, c.mode, got, c.want)
		}
	}
}
