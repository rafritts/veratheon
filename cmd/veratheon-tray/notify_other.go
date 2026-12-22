//go:build !darwin && !linux

package main

import "errors"

func setAccessory() {}

const notifySupported = false

func notify(title, body string) error { return errors.New("not on this system") }
