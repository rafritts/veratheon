//go:build ignore

// gen-app-icons renders the Veratheon PNG app icons from the exact 3:2 five-stripe
// flag geometry onto an obsidian (#101010) tile.
//
// Run from repo root: go run scripts/gen-app-icons.go
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

var seamTop = []float64{
	145.99 / 600.0,
	291.99 / 600.0,
	437.98 / 600.0,
	583.97 / 600.0,
}

const slantNorm = 129.97 / 600.0

var stripeColors = []color.NRGBA{
	{R: 0xFF, G: 0xF8, B: 0xDC, A: 0xFF}, // Cream
	{R: 0xE3, G: 0x1C, B: 0x23, A: 0xFF}, // Red
	{R: 0x00, G: 0x7A, B: 0x33, A: 0xFF}, // Green
	{R: 0x00, G: 0x5E, B: 0xB8, A: 0xFF}, // Blue
	{R: 0x2A, G: 0x34, B: 0x39, A: 0xFF}, // Gunmetal
}

var (
	bgColor   = color.NRGBA{R: 0x10, G: 0x10, B: 0x10, A: 0xFF}
	lineColor = color.NRGBA{R: 0x36, G: 0x36, B: 0x36, A: 0xFF}
)

type spec struct {
	path       string
	size       int
	flagFrac   float64 // flag width as fraction of icon size
	tileRad    float64 // outer tile corner radius as fraction of size (0 = full-bleed square)
	flagRad    float64 // inner flag corner radius as fraction of flag height
	borderFrac float64 // inner flag hairline border as fraction of size
}

func main() {
	specs := []spec{
		{path: "web/assets/public/icon-512.png", size: 512, flagFrac: 0.72, tileRad: 0.0, flagRad: 0.04, borderFrac: 0.008},
		{path: "web/assets/public/icon-maskable-512.png", size: 512, flagFrac: 0.60, tileRad: 0.0, flagRad: 0.04, borderFrac: 0.008},
		{path: "web/assets/public/icon-192.png", size: 192, flagFrac: 0.72, tileRad: 0.0, flagRad: 0.04, borderFrac: 0.010},
		{path: "web/assets/public/apple-touch-icon.png", size: 180, flagFrac: 0.72, tileRad: 0.0, flagRad: 0.04, borderFrac: 0.010},
		{path: "web/assets/public/favicon-32.png", size: 32, flagFrac: 0.88, tileRad: 0.14, flagRad: 0.06, borderFrac: 0.032},
		{path: "cloud/web/public/icon-512.png", size: 512, flagFrac: 0.72, tileRad: 0.0, flagRad: 0.04, borderFrac: 0.008},
	}

	for _, sp := range specs {
		img := render(sp)
		if err := os.MkdirAll(filepath.Dir(sp.path), 0o755); err != nil {
			panic(err)
		}
		f, err := os.Create(sp.path)
		if err != nil {
			panic(err)
		}
		if err := png.Encode(f, img); err != nil {
			panic(err)
		}
		_ = f.Close()
		_, _ = os.Stdout.WriteString(fmt.Sprintf("Wrote %s (%dx%d)\n", sp.path, sp.size, sp.size))
	}
}

func render(sp spec) *image.NRGBA {
	sz := sp.size
	img := image.NewNRGBA(image.Rect(0, 0, sz, sz))

	fw := float64(sz) * sp.flagFrac
	fh := fw * (2.0 / 3.0)
	fx0 := (float64(sz) - fw) / 2.0
	fy0 := (float64(sz) - fh) / 2.0
	fr := fh * sp.flagRad
	border := math.Max(1.0, float64(sz)*sp.borderFrac)
	tileR := float64(sz) * sp.tileRad

	ss := 4
	if sz <= 64 {
		ss = 8
	}
	inv := 1.0 / float64(ss)
	nSamples := float64(ss * ss)

	for py := 0; py < sz; py++ {
		for px := 0; px < sz; px++ {
			var sr, sg, sb, sa float64
			for sy := 0; sy < ss; sy++ {
				y := float64(py) + (float64(sy)+0.5)*inv
				for sx := 0; sx < ss; sx++ {
					x := float64(px) + (float64(sx)+0.5)*inv
					c := sample(x, y, float64(sz), tileR, fx0, fy0, fw, fh, fr, border)
					a := float64(c.A) / 255.0
					sr += float64(c.R) * a
					sg += float64(c.G) * a
					sb += float64(c.B) * a
					sa += a
				}
			}
			avgA := sa / nSamples
			if avgA <= 1e-6 {
				continue
			}
			img.SetNRGBA(px, py, color.NRGBA{
				R: clamp8(sr / sa),
				G: clamp8(sg / sa),
				B: clamp8(sb / sa),
				A: clamp8(avgA * 255.0),
			})
		}
	}
	return img
}

func sample(x, y, sz, tileR, fx0, fy0, fw, fh, fr, border float64) color.NRGBA {
	if tileR > 0 {
		if roundedRectSDF(x, y, 0, 0, sz, sz, tileR) > 0 {
			return color.NRGBA{}
		}
	}
	// Outer border around the flag
	outerSDF := roundedRectSDF(x, y, fx0-border, fy0-border, fw+2*border, fh+2*border, fr+border*0.6)
	if outerSDF > 0 {
		return bgColor
	}
	innerSDF := roundedRectSDF(x, y, fx0, fy0, fw, fh, fr)
	if innerSDF > 0 {
		return lineColor
	}
	u := (x - fx0) / fw
	v := (y - fy0) / fh
	idx := 0
	for _, st := range seamTop {
		if u >= st-slantNorm*v {
			idx++
		}
	}
	return stripeColors[idx]
}

func roundedRectSDF(x, y, rx, ry, rw, rh, rad float64) float64 {
	cx := rx + rw/2.0
	cy := ry + rh/2.0
	hx := rw/2.0 - rad
	hy := rh/2.0 - rad
	dx := math.Abs(x-cx) - hx
	dy := math.Abs(y-cy) - hy
	return math.Hypot(math.Max(dx, 0), math.Max(dy, 0)) + math.Min(math.Max(dx, dy), 0) - rad
}

func clamp8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}
