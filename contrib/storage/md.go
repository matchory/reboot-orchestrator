package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

// checkMD looks at every md array under root's /sys/block. A rebuild defers;
// check and repair do not, since they resume after the reboot. An array with
// no sync_action (raid0, linear, containers) has nothing to rebuild.
func checkMD(root string) (int, string) {
	dirs, err := filepath.Glob(filepath.Join(root, "sys/block/md*/md"))
	if err != nil {
		return hookexit.Fail, "md: " + err.Error()
	}
	slices.Sort(dirs)
	// A degraded array that nothing rebuilds needs a human, so it wins over
	// a rebuild elsewhere, which would only retry.
	var rebuilding string
	for _, dir := range dirs {
		name := filepath.Base(filepath.Dir(dir))
		action, err := readAttr(dir, "sync_action")
		if err != nil {
			return hookexit.Fail, fmt.Sprintf("%s: %v", name, err)
		}
		switch action {
		case "resync", "recover", "reshape":
			if rebuilding == "" {
				rebuilding = name + ": " + action
			}
			continue
		}
		d, err := readAttr(dir, "degraded")
		if err != nil {
			return hookexit.Fail, fmt.Sprintf("%s: %v", name, err)
		}
		if d != "" && d != "0" {
			return hookexit.Fail, name + ": degraded"
		}
	}
	if rebuilding != "" {
		return hookexit.TempFail, rebuilding
	}
	return hookexit.Pass, ""
}

// readAttr reads a sysfs attribute, "" when the array has none.
func readAttr(dir, name string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(b)), err
}
