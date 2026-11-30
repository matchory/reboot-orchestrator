package main

import (
	"context"
	"errors"
	"fmt"

	godbus "github.com/godbus/dbus/v5"
)

const logindDest = "org.freedesktop.login1"

// logind lists sessions over the system bus, connecting on first use so a host
// with the override file never needs the bus.
type logind struct{}

func (logind) Sessions(ctx context.Context) ([]session, error) {
	bus, err := godbus.ConnectSystemBus()
	if err != nil {
		return nil, fmt.Errorf("connecting to the system bus: %w", err)
	}
	defer bus.Close()

	var list []struct {
		ID   string
		UID  uint32
		User string
		Seat string
		Path godbus.ObjectPath
	}
	if err := bus.Object(logindDest, "/org/freedesktop/login1").
		CallWithContext(ctx, logindDest+".Manager.ListSessions", 0).Store(&list); err != nil {
		return nil, fmt.Errorf("listing sessions: %w", err)
	}
	out := make([]session, 0, len(list))
	for _, e := range list {
		var props map[string]godbus.Variant
		err := bus.Object(logindDest, e.Path).
			CallWithContext(ctx, "org.freedesktop.DBus.Properties.GetAll", 0, logindDest+".Session").Store(&props)
		if vanished(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("session %s: %w", e.ID, err)
		}
		var s session
		for name, dst := range map[string]any{
			"Name": &s.User, "TTY": &s.TTY, "Remote": &s.Remote,
			"RemoteHost": &s.RemoteHost, "Class": &s.Class, "State": &s.State,
		} {
			v, ok := props[name]
			if !ok {
				return nil, fmt.Errorf("session %s: no %s property", e.ID, name)
			}
			if err := v.Store(dst); err != nil {
				return nil, fmt.Errorf("session %s %s: %w", e.ID, name, err)
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// vanished reports whether err says the session ended after it was listed.
func vanished(err error) bool {
	var de godbus.Error
	if !errors.As(err, &de) {
		return false
	}
	return de.Name == "org.freedesktop.DBus.Error.UnknownObject" || de.Name == logindDest+".NoSuchSession"
}
