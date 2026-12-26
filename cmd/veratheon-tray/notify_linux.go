//go:build linux

package main

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
)

func setAccessory() {}

const notifySupported = true

func notify(title, body string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dbus.SessionBus()
	if err != nil {
		return err
	}
	obj := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
	return obj.CallWithContext(ctx, "org.freedesktop.Notifications.Notify", 0,
		"Veratheon", uint32(0), "", title, body, []string{}, map[string]dbus.Variant{}, int32(-1)).Err
}
