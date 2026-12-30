//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>

// Accessory app: menu bar item only, no Dock icon, never steals focus.
static void veratheonAccessory(void) {
  dispatch_async(dispatch_get_main_queue(), ^{
    [[NSApplication sharedApplication] setActivationPolicy:NSApplicationActivationPolicyAccessory];
  });
}
*/
import "C"

import (
	"context"
	"os/exec"
	"time"
)

func setAccessory() { C.veratheonAccessory() }

const notifySupported = true

func notify(title, body string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "osascript",
		"-e", "on run argv",
		"-e", "display notification (item 1 of argv) with title (item 2 of argv)",
		"-e", "end run",
		"--", body, title,
	).Run()
}
