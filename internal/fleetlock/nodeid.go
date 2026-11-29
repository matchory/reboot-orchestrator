package fleetlock

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"
)

// appID is frozen: changing it changes every node's lock identity.
var appID = []byte{0xa3, 0xf1, 0xc2, 0x7e, 0x5b, 0x8d, 0x4e, 0x09, 0xb6, 0xc1, 0xd2, 0xe3, 0xf4, 0xa5, 0xb6, 0xc7}

// NodeID derives the app-specific machine id as sd_id128_get_machine_app_specific does.
func NodeID(machineID []byte) string {
	m := hmac.New(sha256.New, machineID)
	m.Write(appID)
	b := m.Sum(nil)[:16]
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return hex.EncodeToString(b)
}

// ReadMachineID reads etc/machine-id: 32 hex characters and an optional newline.
func ReadMachineID(fsys fs.FS) ([]byte, error) {
	data, err := fs.ReadFile(fsys, "etc/machine-id")
	if err != nil {
		return nil, err
	}
	s := strings.TrimSuffix(string(data), "\n")
	if len(s) != 32 {
		return nil, fmt.Errorf("machine id: want 32 hex characters, got %q", s)
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, errors.New("machine id: not hex")
	}
	return b, nil
}
