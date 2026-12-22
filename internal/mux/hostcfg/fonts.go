package hostcfg

import (
	"encoding/json"
	"html"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// FontFace describes one font face file inside a font pack.
type FontFace struct {
	URL    string `json:"url"`
	Weight any    `json:"weight,omitempty"`
	Style  string `json:"style,omitempty"`
	Format string `json:"format,omitempty"`
}

// FontPack is one selectable terminal font entry sent to the web client.
type FontPack struct {
	ID      string     `json:"id"`
	Label   string     `json:"label"`
	Family  string     `json:"family"`
	Faces   []FontFace `json:"faces,omitempty"`
	Preview string     `json:"preview,omitempty"`
	Owner   bool       `json:"owner,omitempty"`
}

type rawFontPack struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Family  string `json:"family"`
	Preview string `json:"preview"`
	Faces   []struct {
		File   string `json:"file"`
		Weight any    `json:"weight"`
		Style  string `json:"style"`
		Format string `json:"format"`
	} `json:"faces"`
}

// ScanEmbeddedFonts reads bundled font packs from an fs.FS rooted at fontsDir.
func ScanEmbeddedFonts(fsys fs.FS, fontsDir, urlBase string) []FontPack {
	entries, err := fs.ReadDir(fsys, fontsDir)
	if err != nil {
		return nil
	}
	var packs []FontPack
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, err := fs.ReadFile(fsys, path.Join(fontsDir, e.Name(), "font.json"))
		if err != nil {
			continue
		}
		var rp rawFontPack
		if err := json.Unmarshal(raw, &rp); err != nil || rp.ID == "" || rp.Family == "" {
			continue
		}
		if rp.Label == "" {
			rp.Label = rp.ID
		}
		fp := FontPack{ID: rp.ID, Label: rp.Label, Family: rp.Family}
		for _, f := range rp.Faces {
			if f.File == "" {
				continue
			}
			fp.Faces = append(fp.Faces, FontFace{
				URL:    strings.TrimRight(urlBase, "/") + "/" + e.Name() + "/" + f.File,
				Weight: f.Weight,
				Style:  f.Style,
				Format: f.Format,
			})
		}
		if rp.Preview != "" {
			fp.Preview = strings.TrimRight(urlBase, "/") + "/" + e.Name() + "/" + rp.Preview
		}
		packs = append(packs, fp)
	}
	sort.Slice(packs, func(i, j int) bool { return packs[i].Label < packs[j].Label })
	return packs
}

// FontsMetaTag renders the <meta name="tyrant-fonts" ...> tag read by the web client.
func FontsMetaTag(packs []FontPack) string {
	b, _ := json.Marshal(packs)
	return `<meta name="tyrant-fonts" content="` + html.EscapeString(string(b)) + `">`
}
