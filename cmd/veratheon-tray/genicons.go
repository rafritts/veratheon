//go:build ignore

// genicons renders the Veratheon tray icons (mono macOS template + color Linux)
// from the exact 3:2 five-stripe flag geometry in web/assets/public/favicon.svg.
//
// Run: go run genicons.go
// Optional preview sheet: go run genicons.go --preview /tmp/preview.png
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

const (
	iconSize = 32 // 16pt @2x Retina (fyne.io/systray sets NSImage to 16x16pt)
	subSamp  = 8  // 8x8 supersampling = 64 samples/pixel for crisp anti-aliasing
)

// Exact geometry from web/assets/public/favicon.svg (viewBox="0 0 600 400"):
// Five slanted stripes at slope dx/dy = -129.97 / 400.
// Four diagonal seam lines start at x = 145.99, 291.99, 437.98, 583.97 on y=0.
var seamTop = []float64{
	145.99 / 600.0,
	291.99 / 600.0,
	437.98 / 600.0,
	583.97 / 600.0,
}

const slantNorm = 129.97 / 600.0 // horizontal leftward shift from top (v=0) to bottom (v=1)

var stripeColors = []color.NRGBA{
	{R: 0xFF, G: 0xF8, B: 0xDC, A: 0xFF}, // Cream
	{R: 0xE3, G: 0x1C, B: 0x23, A: 0xFF}, // Red
	{R: 0x00, G: 0x7A, B: 0x33, A: 0xFF}, // Green
	{R: 0x00, G: 0x5E, B: 0xB8, A: 0xFF}, // Blue
	{R: 0x2A, G: 0x34, B: 0x39, A: 0xFF}, // Gunmetal
}

// Flag bounds inside 32x32: 30x20 centered = exact 3:2 ratio.
const (
	flagX0 = 1.0
	flagY0 = 6.0
	flagW  = 30.0
	flagH  = 20.0
	flagR  = 2.2 // rounded corner radius in 32px space (~1.1pt)
)

// Waiting badge dot (top-right) and unreachable slash (top-left to bottom-right).
const (
	dotCX  = 27.0
	dotCY  = 6.5
	dotR   = 3.8
	dotGap = 1.7

	slashX1  = 5.0
	slashY1  = 3.0
	slashX2  = 27.0
	slashY2  = 29.0
	slashW   = 2.5
	slashGap = 1.8
)

var states = []string{"running", "waiting", "unreachable", "unreachable-waiting", "stopped"}

func main() {
	previewPath := flag.String("preview", "", "optional path to write a dark/light preview sheet PNG")
	outDir := flag.String("out", "icons", "output directory for icons")
	flag.Parse()

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	rendered := map[string]*image.NRGBA{}
	for _, st := range states {
		mono := renderIcon(true, st)
		col := renderIcon(false, st)
		rendered["mono-"+st] = mono
		rendered["color-"+st] = col
		writePNG(filepath.Join(*outDir, "mono-"+st+".png"), mono)
		writePNG(filepath.Join(*outDir, "color-"+st+".png"), col)
	}
	fmt.Printf("Generated %d icons in %s\n", len(rendered), *outDir)

	if *previewPath != "" {
		sheet := renderPreviewSheet(rendered)
		writePNG(*previewPath, sheet)
		fmt.Printf("Wrote preview sheet to %s\n", *previewPath)
	}
}

func writePNG(path string, img image.Image) {
	f, err := os.Create(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func renderIcon(mono bool, state string) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, iconSize, iconSize))
	dot := state == "waiting" || state == "unreachable-waiting"
	slash := state == "unreachable" || state == "unreachable-waiting"
	stopped := state == "stopped"

	inv := 1.0 / float64(subSamp)
	nSamples := float64(subSamp * subSamp)

	for py := 0; py < iconSize; py++ {
		for px := 0; px < iconSize; px++ {
			var sumR, sumG, sumB, sumA float64
			for sy := 0; sy < subSamp; sy++ {
				y := float64(py) + (float64(sy)+0.5)*inv
				for sx := 0; sx < subSamp; sx++ {
					x := float64(px) + (float64(sx)+0.5)*inv
					r, g, b, a := samplePixel(x, y, mono, dot, slash, stopped)
					sumR += r * a
					sumG += g * a
					sumB += b * a
					sumA += a
				}
			}
			avgA := sumA / nSamples
			if avgA <= 1e-6 {
				continue
			}
			outR := clamp8(sumR / sumA * 255.0)
			outG := clamp8(sumG / sumA * 255.0)
			outB := clamp8(sumB / sumA * 255.0)
			outA := clamp8(avgA * 255.0)
			if mono {
				outR, outG, outB = 0, 0, 0
			} else {
				// fyne.io/systray on Linux reads low bytes of premultiplied 16-bit RGBA()
				// channels (byte(r) instead of byte(r>>8)), which corrupts semi-transparent
				// pixels (0 < A < 255). Keep color icons strictly binary alpha (0 or 255)
				// so R*0x101 has identical high and low bytes.
				if avgA < 0.5 {
					continue
				}
				outA = 255
			}
			img.SetNRGBA(px, py, color.NRGBA{R: outR, G: outG, B: outB, A: outA})
		}
	}
	return img
}

// samplePixel evaluates a single supersampled point (x,y) in [0,32]x[0,32].
func samplePixel(x, y float64, mono, dot, slash, stopped bool) (r, g, b, a float64) {
	// Waiting dot sits on top of everything.
	if dot {
		d := math.Hypot(x-dotCX, y-dotCY)
		if d <= dotR {
			if mono {
				return 0, 0, 0, 1
			}
			return 0xE3 / 255.0, 0x1C / 255.0, 0x23 / 255.0, 1
		}
		if d <= dotR+dotGap {
			return 0, 0, 0, 0 // transparent halo carved around badge dot
		}
	}

	// Unreachable slash sits over the flag (below waiting dot).
	if slash {
		d := distToSegment(x, y, slashX1, slashY1, slashX2, slashY2)
		if d <= slashW/2.0 {
			if mono {
				return 0, 0, 0, 1
			}
			// On color panels (light or dark), a dark slash with a crisp cream core stands out everywhere.
			if d <= slashW/2.0-0.65 {
				return 0xF5 / 255.0, 0xF2 / 255.0, 0xEC / 255.0, 1
			}
			return 0x14 / 255.0, 0x14 / 255.0, 0x14 / 255.0, 1
		}
		if d <= slashW/2.0+slashGap {
			return 0, 0, 0, 0 // transparent halo carved around slash
		}
	}

	// Signed distance to rounded flag rectangle (negative = inside).
	sdf := roundedRectSDF(x, y, flagX0, flagY0, flagW, flagH, flagR)
	if sdf > 0 {
		return 0, 0, 0, 0
	}

	// Normalized coordinates inside the 3:2 flag.
	u := (x - flagX0) / flagW
	v := (y - flagY0) / flagH

	// Distance in pixels to the nearest of the 4 slanted seam lines.
	minSeamPx := minSeamDistPx(x, y)

	if mono {
		if stopped {
			// Stopped look: clean crisp outline of the flag + thin diagonal seam strokes at 55% alpha.
			if sdf >= -2.0 || minSeamPx <= 0.75 {
				return 0, 0, 0, 0.55
			}
			return 0, 0, 0, 0
		}
		// Running / waiting / unreachable mono template look:
		// Solid black flag with the 4 diagonal slants cleanly carved out as transparent cuts.
		const cutHalfWidthPx = 1.05 // 2.1px wide transparent channel (~1.05pt on Retina)
		if minSeamPx <= cutHalfWidthPx {
			return 0, 0, 0, 0
		}
		return 0, 0, 0, 1
	}

	// Color icon (Linux / non-template fallback):
	// Crisp 1px opaque border around the 3:2 flag so cream/gunmetal edges hold on any panel.
	if sdf >= -1.0 {
		if stopped {
			return 0x4A / 255.0, 0x4A / 255.0, 0x4A / 255.0, 1.0
		}
		return 0x24 / 255.0, 0x24 / 255.0, 0x24 / 255.0, 1.0
	}

	// Pick stripe index 0..4 from the exact slanted seams.
	idx := 0
	for _, st := range seamTop {
		seamU := st - slantNorm*v
		if u >= seamU {
			idx++
		}
	}
	c := stripeColors[idx]
	cr, cg, cb := float64(c.R)/255.0, float64(c.G)/255.0, float64(c.B)/255.0
	if stopped {
		// Muted opaque greyscale tint so stopped reads clearly on dark and light Linux panels
		// without semi-transparent pixels triggering systray's low-byte color corruption.
		lum := 0.299*cr + 0.587*cg + 0.114*cb
		muted := 0.45*lum + 0.22
		cr = 0.12*cr + 0.88*muted
		cg = 0.12*cg + 0.88*muted
		cb = 0.12*cb + 0.88*muted
		return cr, cg, cb, 1.0
	}
	return cr, cg, cb, 1.0
}

// minSeamDistPx returns the perpendicular Euclidean distance in 32px space from (x, y)
// to the closest of the 4 Veratheon diagonal seam lines.
func minSeamDistPx(x, y float64) float64 {
	// Line equation for seam k:
	//   x_seam(y) = flagX0 + (seamTop[k] - slantNorm * (y - flagY0)/flagH) * flagW
	// Rewrite as: (x - x0_k) + m * (y - flagY0) = 0, where m = slantNorm * flagW / flagH.
	m := slantNorm * flagW / flagH
	denom := math.Hypot(1.0, m)
	best := math.Inf(1)
	dy := y - flagY0
	for _, st := range seamTop {
		x0 := flagX0 + st*flagW
		d := math.Abs((x-x0)+m*dy) / denom
		if d < best {
			best = d
		}
	}
	return best
}

func roundedRectSDF(x, y, rx, ry, rw, rh, rad float64) float64 {
	cx := rx + rw/2.0
	cy := ry + rh/2.0
	hx := rw/2.0 - rad
	hy := rh/2.0 - rad
	dx := math.Abs(x-cx) - hx
	dy := math.Abs(y-cy) - hy
	ox := math.Max(dx, 0)
	oy := math.Max(dy, 0)
	return math.Hypot(ox, oy) + math.Min(math.Max(dx, dy), 0) - rad
}

func distToSegment(px, py, x1, y1, x2, y2 float64) float64 {
	vx, vy := x2-x1, y2-y1
	wx, wy := px-x1, py-y1
	l2 := vx*vx + vy*vy
	t := 0.0
	if l2 > 0 {
		t = (wx*vx + wy*vy) / l2
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
	}
	return math.Hypot(px-(x1+t*vx), py-(y1+t*vy))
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

// renderPreviewSheet creates a visual verification PNG showing all 5 states at 6x zoom
// on: Row 0 = macOS Dark Menu Bar (template inverted white), Row 1 = macOS Light Menu Bar (black),
// Row 2 = Color icons on dark panel, Row 3 = Color icons on light panel.
func renderPreviewSheet(icons map[string]*image.NRGBA) *image.NRGBA {
	const (
		scale = 6
		pad   = 18
		cell  = iconSize * scale // 192
		rows  = 4
		cols  = 5
	)
	w := pad + cols*(cell+pad)
	h := pad + rows*(cell+pad)
	sheet := image.NewNRGBA(image.Rect(0, 0, w, h))

	rowBg := []color.NRGBA{
		{R: 0x22, G: 0x22, B: 0x24, A: 0xFF}, // macOS Dark menu bar
		{R: 0xE8, G: 0xE8, B: 0xEC, A: 0xFF}, // macOS Light menu bar
		{R: 0x22, G: 0x22, B: 0x24, A: 0xFF}, // Linux dark panel
		{R: 0xE8, G: 0xE8, B: 0xEC, A: 0xFF}, // Linux light panel
	}

	for row := 0; row < rows; row++ {
		y0 := pad + row*(cell+pad)
		// Fill row band with its menu bar background.
		for y := y0 - pad/2; y < y0+cell+pad/2; y++ {
			if y < 0 || y >= h {
				continue
			}
			for x := 0; x < w; x++ {
				sheet.SetNRGBA(x, y, rowBg[row])
			}
		}
		for col, st := range states {
			x0 := pad + col*(cell+pad)
			key := "mono-" + st
			invertWhite := false
			if row == 0 {
				invertWhite = true // macOS dark menu bar tints template image white
			} else if row >= 2 {
				key = "color-" + st
			}
			src := icons[key]
			for py := 0; py < iconSize; py++ {
				for px := 0; px < iconSize; px++ {
					c := src.NRGBAAt(px, py)
					if invertWhite {
						c.R, c.G, c.B = 0xF5, 0xF5, 0xF7
					}
					blended := alphaBlend(rowBg[row], c)
					for dy := 0; dy < scale; dy++ {
						for dx := 0; dx < scale; dx++ {
							sheet.SetNRGBA(x0+px*scale+dx, y0+py*scale+dy, blended)
						}
					}
				}
			}
		}
	}
	return sheet
}

func alphaBlend(bg, fg color.NRGBA) color.NRGBA {
	a := float64(fg.A) / 255.0
	return color.NRGBA{
		R: clamp8(float64(fg.R)*a + float64(bg.R)*(1-a)),
		G: clamp8(float64(fg.G)*a + float64(bg.G)*(1-a)),
		B: clamp8(float64(fg.B)*a + float64(bg.B)*(1-a)),
		A: 0xFF,
	}
}
