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
	"os/exec"
	"strings"
)

func setAccessory() { C.veratheonAccessory() }

const notifySupported = true

func notify(title, body string) error {
	q := func(s string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
	}
	return exec.Command("osascript", "-e", "display notification "+q(body)+" with title "+q(title)).Run()
}
