// Package markdown reads the Markdown structure of stored text: its lines
// as a bot counts them, its headings, and the outline a read shows.
package markdown

import (
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
)

// Heading is one Markdown heading and the lines its section spans,
// subsections included.
type Heading struct {
	Level    int
	Text     string
	From, To int // 1-based, inclusive
}

// Outline returns the ATX headings of a text, outside code blocks.
func Outline(body string) []Heading {
	lines := Lines(body)
	var out []Heading
	fence := ""
	for i, l := range lines {
		t := strings.TrimLeft(l, " ")
		if len(l)-len(t) <= 3 {
			if f := fenceRun(t); f != "" {
				switch {
				case fence == "":
					fence = f
				case strings.HasPrefix(f, fence):
					fence = ""
				}
				continue
			}
		}
		if fence != "" || len(l)-len(t) > 3 {
			continue
		}
		n := 0
		for n < len(t) && t[n] == '#' {
			n++
		}
		if n == 0 || n > 6 || (n < len(t) && t[n] != ' ' && t[n] != '\t') {
			continue
		}
		text := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(t[n:]), "#"))
		if text == "" {
			continue
		}
		out = append(out, Heading{Level: n, Text: text, From: i + 1})
	}
	for i := range out {
		out[i].To = len(lines)
		for j := i + 1; j < len(out); j++ {
			if out[j].Level <= out[i].Level {
				out[i].To = out[j].From - 1
				break
			}
		}
	}
	return out
}

func fenceRun(s string) string {
	for _, c := range []byte{'`', '~'} {
		n := 0
		for n < len(s) && s[n] == c {
			n++
		}
		if n >= 3 {
			return s[:n]
		}
	}
	return ""
}

// Lines splits a text into the lines a bot counts: a final newline
// ends the last line rather than starting an empty one.
func Lines(body string) []string {
	if body == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(body, "\n"), "\n")
}

// maxOutline is the most headings an outline shows.
const maxOutline = 30

// RenderOutline writes an outline, indented, at most maxOutline headings.
// When there are more, deeper levels are dropped first, and what was left
// out is counted, never hidden.
func RenderOutline(hs []Heading, indent string) []string {
	shown := hs
	for depth := 6; len(shown) > maxOutline && depth > 1; depth-- {
		var keep []Heading
		for _, h := range hs {
			if h.Level < depth {
				keep = append(keep, h)
			}
		}
		if len(keep) == 0 {
			break
		}
		shown = keep
	}
	more := len(hs) - len(shown)
	if len(shown) > maxOutline {
		more += len(shown) - maxOutline
		shown = shown[:maxOutline]
	}
	minLevel := 6
	for _, h := range shown {
		minLevel = min(minLevel, h.Level)
	}
	var out []string
	for _, h := range shown {
		rng := "L" + strconv.Itoa(h.From) + "-" + strconv.Itoa(h.To)
		out = append(out, indent+answer.Pad(rng, 11)+strings.Repeat("  ", h.Level-minLevel)+strings.Repeat("#", h.Level)+" "+answer.Clip(h.Text, 80))
	}
	if more > 0 {
		out = append(out, indent+strconv.Itoa(more)+" more headings, deeper or further down, not shown")
	}
	return out
}
