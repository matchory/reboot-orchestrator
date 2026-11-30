package main

import (
	"errors"
	"fmt"
	"testing"

	godbus "github.com/godbus/dbus/v5"
)

func TestVanished(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"unknown object":  {godbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject"}, true},
		"no such session": {fmt.Errorf("x: %w", godbus.Error{Name: "org.freedesktop.login1.NoSuchSession"}), true},
		"other dbus":      {godbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"}, false},
		"plain":           {errors.New("boom"), false},
		"nil":             {nil, false},
	} {
		if got := vanished(tc.err); got != tc.want {
			t.Errorf("%s: vanished = %v", name, got)
		}
	}
}
