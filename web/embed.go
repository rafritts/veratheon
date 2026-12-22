// Package web embeds the static frontend, icon set, and vendor assets into the
// single veratheon binary.
package web

import "embed"

//go:embed all:assets
var Assets embed.FS
