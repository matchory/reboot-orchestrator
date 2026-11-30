package main

import (
	"context"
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
		obj := bus.Object(logindDest, e.Path)
		var s session
		for name, dst := range map[string]any{
			"Name": &s.User, "TTY": &s.TTY, "Remote": &s.Remote,
			"RemoteHost": &s.RemoteHost, "Class": &s.Class, "State": &s.State,
		} {
			if err := getProperty(ctx, obj, name, dst); err != nil {
				return nil, fmt.Errorf("session %s %s: %w", e.ID, name, err)
			}
		}
		out = append(out, s)
	}
	return out, nil
}

func getProperty(ctx context.Context, obj godbus.BusObject, name string, dst any) error {
	var v godbus.Variant
	err := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, logindDest+".Session", name).Store(&v)
	if err != nil {
		return err
	}
	return v.Store(dst)
}
