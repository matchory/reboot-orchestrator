package fleetlock

import (
	"bytes"
	"regexp"
	"testing"
	"testing/fstest"
)

var mid = bytes.Repeat([]byte{0x5a}, 16)

func TestNodeIDVersionBits(t *testing.T) {
	id := NodeID(mid)
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(id) {
		t.Fatalf("id %q", id)
	}
	if id[12] != '4' {
		t.Fatalf("version nibble %c in %s", id[12], id)
	}
	if v := id[16]; v != '8' && v != '9' && v != 'a' && v != 'b' {
		t.Fatalf("variant nibble %c in %s", v, id)
	}
}

func TestNodeIDDeterministic(t *testing.T) {
	if NodeID(mid) != NodeID(mid) {
		t.Fatal("not deterministic")
	}
	other := bytes.Repeat([]byte{0x5b}, 16)
	if NodeID(mid) == NodeID(other) {
		t.Fatal("same id for different machines")
	}
}

func TestReadMachineID(t *testing.T) {
	for name, tc := range map[string]struct {
		content string
		ok      bool
	}{
		"newline":    {"0123456789abcdef0123456789abcdef\n", true},
		"no newline": {"0123456789abcdef0123456789abcdef", true},
		"short":      {"0123456789abcdef\n", false},
		"not hex":    {"0123456789abcdef0123456789abcdeg\n", false},
		"two lines":  {"0123456789abcdef0123456789abcdef\n\n", false},
		"empty":      {"", false},
	} {
		t.Run(name, func(t *testing.T) {
			b, err := ReadMachineID(fstest.MapFS{"etc/machine-id": {Data: []byte(tc.content)}})
			if tc.ok != (err == nil) {
				t.Fatalf("err %v", err)
			}
			if tc.ok && (len(b) != 16 || b[0] != 0x01 || b[15] != 0xef) {
				t.Fatalf("bytes %x", b)
			}
		})
	}
	if _, err := ReadMachineID(fstest.MapFS{}); err == nil {
		t.Fatal("missing file accepted")
	}
}
