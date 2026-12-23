package hostcfg

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
)

type iconVocab struct {
	Web struct {
		Dir string `json:"dir"`
	} `json:"web"`
	Custom struct {
		Dir string `json:"dir"`
	} `json:"custom"`
	Icons map[string]struct {
		Web    string `json:"web"`
		Custom bool   `json:"custom"`
	} `json:"icons"`
	Agents struct {
		Marks map[string]struct {
			Scale float64 `json:"scale"`
		} `json:"marks"`
	} `json:"agents"`
}

type keepAttr struct {
	name string
	re   *regexp.Regexp
}

var (
	svgElemRe = regexp.MustCompile(`(?s)<svg\b([^>]*)>(.*?)</svg>`)
	commentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
	keepAttrs = []keepAttr{
		{"viewBox", regexp.MustCompile(`\sviewBox="([^"]*)"`)},
		{"fill", regexp.MustCompile(`\sfill="([^"]*)"`)},
		{"stroke", regexp.MustCompile(`\sstroke="([^"]*)"`)},
		{"stroke-linecap", regexp.MustCompile(`\sstroke-linecap="([^"]*)"`)},
		{"stroke-linejoin", regexp.MustCompile(`\sstroke-linejoin="([^"]*)"`)},
	}
)

// Icons builds the inline SVG symbol sprite and reads agent mark scales from an fs.FS.
type Icons struct {
	Sprite     string
	MarkScales map[string]float64
}

// LoadIcons reads icons/icons.json and its SVG files from fsys rooted at iconsDir.
func LoadIcons(fsys fs.FS, iconsDir string) (*Icons, error) {
	raw, err := fs.ReadFile(fsys, path.Join(iconsDir, "icons.json"))
	if err != nil {
		return nil, err
	}
	var vocab iconVocab
	if err := json.Unmarshal(raw, &vocab); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(vocab.Icons))
	for id := range vocab.Icons {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var syms strings.Builder
	syms.WriteString(`<svg id="icon-sprite" xmlns="http://www.w3.org/2000/svg" aria-hidden="true" hidden>`)
	for _, id := range ids {
		entry := vocab.Icons[id]
		sub := vocab.Web.Dir
		if entry.Custom {
			sub = vocab.Custom.Dir
		}
		svgBytes, err := fs.ReadFile(fsys, path.Join(iconsDir, sub, entry.Web+".svg"))
		if err != nil {
			return nil, fmt.Errorf("icon %s: %w", id, err)
		}
		sym, err := symbolFor(id, string(svgBytes))
		if err != nil {
			return nil, err
		}
		syms.WriteString(sym)
	}
	syms.WriteString(`</svg>`)

	scales := map[string]float64{}
	for id, m := range vocab.Agents.Marks {
		if m.Scale != 0 {
			scales[id] = m.Scale
		}
	}
	return &Icons{Sprite: syms.String(), MarkScales: scales}, nil
}

func symbolFor(id, svgText string) (string, error) {
	m := svgElemRe.FindStringSubmatch(svgText)
	if len(m) != 3 {
		return "", fmt.Errorf("icon %s: no <svg> element", id)
	}
	var attrs strings.Builder
	for _, a := range keepAttrs {
		if am := a.re.FindStringSubmatch(m[1]); len(am) == 2 {
			attrs.WriteString(" " + a.name + `="` + am[1] + `"`)
		}
	}
	body := commentRe.ReplaceAllString(m[2], "")
	var lines []string
	for _, l := range strings.Split(body, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			lines = append(lines, t)
		}
	}
	return fmt.Sprintf(`<symbol id="i-%s"%s>%s</symbol>`, id, attrs.String(), strings.Join(lines, "")), nil
}

// WithSprite injects the inline SVG symbol sprite right after <body...>.
func (ic *Icons) WithSprite(html string) string {
	if ic == nil || ic.Sprite == "" {
		return html
	}
	idx := strings.Index(html, "<body")
	if idx < 0 {
		return html
	}
	end := strings.IndexByte(html[idx:], '>')
	if end < 0 {
		return html
	}
	pos := idx + end + 1
	return html[:pos] + "\n" + ic.Sprite + html[pos:]
}
