package web

import (
	"io/fs"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var (
	cssCommentRe = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssVarRe     = regexp.MustCompile(`(--[\w-]+)\s*:\s*([^;]+);`)
	varRefRe     = regexp.MustCompile(`^var\((--[\w-]+)\)$`)
	hexColorRe   = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	anyColorRe   = regexp.MustCompile(`(?i)#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?)\(`)
	themeMetaRe  = regexp.MustCompile(`<meta name="theme-color"[^>]*>`)
)

func parseBlock(t *testing.T, css, selector string) map[string]string {
	t.Helper()
	idx := strings.Index(css, selector+" {")
	if idx < 0 {
		t.Fatalf("missing selector %q in style.css", selector)
	}
	open := strings.IndexByte(css[idx:], '{') + idx + 1
	closeIdx := strings.Index(css[open:], "\n}") + open
	body := cssCommentRe.ReplaceAllString(css[open:closeIdx], "")
	vars := map[string]string{}
	for _, m := range cssVarRe.FindAllStringSubmatch(body, -1) {
		vars[m[1]] = strings.TrimSpace(m[2])
	}
	return vars
}

func resolveHex(t *testing.T, theme string, vars map[string]string, name string) string {
	t.Helper()
	v := vars[name]
	for i := 0; i < 5; i++ {
		if m := varRefRe.FindStringSubmatch(v); len(m) == 2 {
			v = vars[m[1]]
		} else {
			break
		}
	}
	if !hexColorRe.MatchString(v) {
		t.Fatalf("%s %s = %q is not a #rrggbb hex colour", theme, name, v)
	}
	return v
}

func luminance(hex string) float64 {
	n, _ := strconv.ParseUint(hex[1:], 16, 32)
	lin := func(c uint64) float64 {
		f := float64(c) / 255.0
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*lin((n>>16)&255) + 0.7152*lin((n>>8)&255) + 0.0722*lin(n&255)
}

func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestVeratheonThemeContrastAndPurity(t *testing.T) {
	rawCSS, err := fs.ReadFile(Assets, "assets/public/style.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(rawCSS)
	themes := map[string]map[string]string{
		"dark":  parseBlock(t, css, `:root, :root[data-theme="dark"]`),
		"light": parseBlock(t, css, `:root[data-theme="light"]`),
	}

	// Exact same token set in both themes.
	keysOf := func(m map[string]string) string {
		var ks []string
		for k := range m {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		return strings.Join(ks, ",")
	}
	if keysOf(themes["dark"]) != keysOf(themes["light"]) {
		t.Fatalf("dark and light theme token sets differ")
	}

	// Verify exact Veratheon brand grounds.
	if got := strings.ToLower(themes["dark"]["--bg"]); got != "#101010" {
		t.Errorf("dark --bg = %q, want #101010", got)
	}
	if got := strings.ToLower(themes["light"]["--bg"]); got != "#f5f2ec" {
		t.Errorf("light --bg = %q, want #f5f2ec", got)
	}

	// Body text, dim text, accent (light), host colours, and 16 ANSI colours >= 4.5:1.
	ansiBase := []string{"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"}
	var ansiTokens []string
	for _, n := range ansiBase {
		ansiTokens = append(ansiTokens, "--ansi-"+n, "--ansi-bright-"+n)
	}
	darkExempt := map[string]bool{"--ansi-black": true, "--ansi-bright-black": true}

	for name, vars := range themes {
		for _, fg := range []string{"--text", "--dim"} {
			for _, bg := range []string{"--bg", "--panel", "--panel-2", "--bg-term"} {
				if r := contrast(resolveHex(t, name, vars, fg), resolveHex(t, name, vars, bg)); r < 4.5 {
					t.Errorf("%s %s on %s contrast %.2f < 4.5", name, fg, bg, r)
				}
			}
		}
		if name == "light" {
			for _, bg := range []string{"--bg", "--panel", "--panel-2"} {
				if r := contrast(resolveHex(t, name, vars, "--accent"), resolveHex(t, name, vars, bg)); r < 4.5 {
					t.Errorf("light --accent on %s contrast %.2f < 4.5", bg, r)
				}
			}
		}
		termBG := resolveHex(t, name, vars, "--bg-term")
		for _, tok := range append([]string{"--term-fg"}, ansiTokens...) {
			r := contrast(resolveHex(t, name, vars, tok), termBG)
			if name == "dark" && darkExempt[tok] {
				continue
			}
			if r < 4.5 {
				t.Errorf("%s %s on --bg-term contrast %.2f < 4.5", name, tok, r)
			}
		}
		for k := range vars {
			if strings.HasPrefix(k, "--host-") {
				for _, bg := range []string{"--panel", "--panel-2", "--row-current"} {
					if r := contrast(resolveHex(t, name, vars, k), resolveHex(t, name, vars, bg)); r < 4.5 {
						t.Errorf("%s %s on %s contrast %.2f < 4.5", name, k, bg, r)
					}
				}
			}
		}
	}

	// Light syntax & diff text >= 4.5:1 on --bg-term.
	lightBG := resolveHex(t, "light", themes["light"], "--bg-term")
	for k := range themes["light"] {
		if strings.HasPrefix(k, "--hl-") || k == "--diff-add-text" || k == "--diff-del-text" || k == "--diff-hunk-text" {
			if r := contrast(resolveHex(t, "light", themes["light"], k), lightBG); r < 4.5 {
				t.Errorf("light %s on --bg-term contrast %.2f < 4.5", k, r)
			}
		}
	}
	if r := contrast(resolveHex(t, "light", themes["light"], "--tmux-black"), resolveHex(t, "light", themes["light"], "--ansi-green")); r < 4.5 {
		t.Errorf("light tmux status strip contrast %.2f < 4.5", r)
	}

	// No hardcoded colours outside the two theme blocks in style.css.
	stripped := cssCommentRe.ReplaceAllString(css, "")
	for _, sel := range []string{`:root, :root[data-theme="dark"] {`, `:root[data-theme="light"] {`} {
		i := strings.Index(stripped, sel)
		end := strings.Index(stripped[i:], "\n}") + i + 2
		stripped = stripped[:i] + stripped[end:]
	}
	for i, line := range strings.Split(stripped, "\n") {
		if anyColorRe.MatchString(line) {
			t.Errorf("hardcoded colour outside theme blocks in style.css:%d: %s", i+1, strings.TrimSpace(line))
		}
	}

	// index.html theme-color matches --bg of both themes.
	rawHTML, err := fs.ReadFile(Assets, "assets/public/index.html")
	if err != nil {
		t.Fatal(err)
	}
	meta := themeMetaRe.FindString(string(rawHTML))
	if !strings.Contains(meta, `data-dark="#101010"`) || !strings.Contains(meta, `data-light="#f5f2ec"`) || !strings.Contains(meta, `content="#101010"`) {
		t.Errorf("index.html theme-color meta mismatch: %s", meta)
	}
}
