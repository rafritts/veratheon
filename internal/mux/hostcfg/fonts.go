package hostcfg

import (
	"encoding/json"
	"html"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// DefaultFontID is the terminal font selected when the user has not chosen one.
const DefaultFontID = "jetbrains-mono"

// FontFace describes one font face file inside a font pack.
type FontFace struct {
	URL       string `json:"url"`
	Weight    any    `json:"weight"`
	WeightMax any    `json:"weightMax,omitempty"`
	Style     string `json:"style"`
	Format    string `json:"format"`
}

// FontPack is one selectable terminal font entry sent to the web client.
type FontPack struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Family     string     `json:"family"`
	Faces      []FontFace `json:"faces"`
	Preview    *string    `json:"preview"`
	Weight     int        `json:"weight"`
	BoldWeight int        `json:"boldWeight"`
	LineHeight float64    `json:"lineHeight"`
	Owner      bool       `json:"owner,omitempty"`
}

type rawFontPack struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Family     string  `json:"family"`
	Preview    string  `json:"preview"`
	Weight     int     `json:"weight"`
	BoldWeight int     `json:"boldWeight"`
	LineHeight float64 `json:"lineHeight"`
	Faces      []struct {
		File      string `json:"file"`
		Weight    any    `json:"weight"`
		WeightMax any    `json:"weightMax"`
		Style     string `json:"style"`
		Format    string `json:"format"`
	} `json:"faces"`
}

// ParseFontPack parses a font.json manifest and resolves face/preview URLs via resolve.
func ParseFontPack(raw []byte, owner bool, resolve func(file string) (string, bool)) (FontPack, bool) {
	var rp rawFontPack
	if err := json.Unmarshal(raw, &rp); err != nil || rp.ID == "" || rp.Name == "" {
		return FontPack{}, false
	}
	family := rp.Family
	if family == "" {
		family = "Veratheon " + rp.Name
	}
	weight := rp.Weight
	if weight == 0 {
		weight = 400
	}
	boldWeight := rp.BoldWeight
	if boldWeight == 0 {
		boldWeight = 700
	}
	lineHeight := rp.LineHeight
	if lineHeight == 0 {
		lineHeight = 1.12
	}
	faces := make([]FontFace, 0, len(rp.Faces))
	for _, f := range rp.Faces {
		if f.File == "" {
			continue
		}
		u, ok := resolve(f.File)
		if !ok {
			continue
		}
		fw := f.Weight
		if fw == nil {
			fw = 400
		}
		style := f.Style
		if style == "" {
			style = "normal"
		}
		format := f.Format
		if format == "" {
			format = "woff2"
		}
		faces = append(faces, FontFace{
			URL:       u,
			Weight:    fw,
			WeightMax: f.WeightMax,
			Style:     style,
			Format:    format,
		})
	}
	if len(faces) == 0 {
		return FontPack{}, false
	}
	var preview *string
	if rp.Preview != "" {
		if u, ok := resolve(rp.Preview); ok {
			preview = &u
		}
	}
	return FontPack{
		ID:         rp.ID,
		Name:       rp.Name,
		Family:     family,
		Faces:      faces,
		Preview:    preview,
		Weight:     weight,
		BoldWeight: boldWeight,
		LineHeight: lineHeight,
		Owner:      owner,
	}, true
}

// ScanEmbeddedFonts reads bundled font packs from an fs.FS rooted at fontsDir.
func ScanEmbeddedFonts(fsys fs.FS, fontsDir, urlBase string) []FontPack {
	entries, err := fs.ReadDir(fsys, fontsDir)
	if err != nil {
		return nil
	}
	base := strings.TrimRight(urlBase, "/")
	var packs []FontPack
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, err := fs.ReadFile(fsys, path.Join(fontsDir, e.Name(), "font.json"))
		if err != nil {
			continue
		}
		fp, ok := ParseFontPack(raw, false, func(file string) (string, bool) {
			return base + "/" + e.Name() + "/" + file, true
		})
		if ok {
			packs = append(packs, fp)
		}
	}
	sort.Slice(packs, func(i, j int) bool { return packs[i].Name < packs[j].Name })
	return packs
}

// FontsMetaTag renders the <meta name="veratheon-fonts" ...> tag read by the web client.
func FontsMetaTag(packs []FontPack) string {
	if packs == nil {
		packs = []FontPack{}
	}
	payload := struct {
		Default string     `json:"default"`
		Packs   []FontPack `json:"packs"`
	}{
		Default: DefaultFontID,
		Packs:   packs,
	}
	b, _ := json.Marshal(payload)
	return `<meta name="veratheon-fonts" content="` + html.EscapeString(string(b)) + `">`
}
