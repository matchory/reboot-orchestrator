package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
)

const (
	overrideFile = "run/reboot-orchestrator/allow-logged-in-users"
	wallMessage  = "reboot-orchestrator: a reboot is pending and waits until you log out. To reboot anyway: touch /run/reboot-orchestrator/allow-logged-in-users"
)

type session struct {
	User, TTY, RemoteHost, Class, State string
	Remote                              bool
}

type sessionLister interface {
	Sessions(ctx context.Context) ([]session, error)
}

// interactive reports whether s is a person at a terminal or over the network;
// manager and background sessions, and ones already closing, are not.
func (s session) interactive() bool {
	return s.Class == "user" && s.State != "closing" && (s.TTY != "" || s.Remote)
}

// check defers (75) while an interactive session exists, unless the operator
// created the override file under root. A failure to tell blocks.
func check(ctx context.Context, root string, l sessionLister, wall func(msg string) error) (int, string) {
	override := filepath.Join(root, overrideFile)
	_, err := os.Stat(override)
	if err == nil {
		return hookexit.Pass, ""
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return hookexit.Fail, fmt.Sprintf("override file %s: %v", override, err)
	}

	sessions, err := l.Sessions(ctx)
	if err != nil {
		return hookexit.Fail, "logind: " + err.Error()
	}
	var users []string
	for _, s := range sessions {
		if s.interactive() && !slices.Contains(users, s.User) {
			users = append(users, s.User)
		}
	}
	if len(users) == 0 {
		return hookexit.Pass, ""
	}
	slices.Sort(users)
	// Best effort: the deferral stands whether or not anyone could be told.
	_ = wall(wallMessage)
	return hookexit.TempFail, "logged in: " + strings.Join(users, ", ")
}
