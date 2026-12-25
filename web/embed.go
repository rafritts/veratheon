// Package web embeds the static frontend, icon set, and vendor assets into the
// single veratheon binary.
package web

import "embed"

//go:embed assets
var Assets embed.FS
