package main

//go:generate go run genicons.go --out icons

// Embedded 32x32 PNG tray icons generated from the Veratheon 3:2 flag geometry:
//   mono-<look>.png   macOS template images (black with carved-out transparent slants, 32px = 16pt @2x)
//   color-<look>.png  color five-stripe flag for Linux / non-template trays

import "embed"

//go:embed icons/*.png
var iconFS embed.FS

var looks = []string{"running", "waiting", "unreachable", "unreachable-waiting", "stopped"}

// iconBytes returns (template, regular) PNG bytes for the given OS and state.
// On macOS, template is the monochrome carved-out flag rendered as an NSImage template
// so macOS automatically tints it white on dark menu bars and black on light menu bars.
func iconBytes(goos, look string) (template, regular []byte) {
	known := false
	for _, l := range looks {
		if l == look {
			known = true
			break
		}
	}
	if !known {
		look = "running"
	}
	read := func(name string) []byte {
		b, _ := iconFS.ReadFile("icons/" + name)
		return b
	}
	if goos == "darwin" {
		return read("mono-" + look + ".png"), read("color-" + look + ".png")
	}
	return nil, read("color-" + look + ".png")
}
