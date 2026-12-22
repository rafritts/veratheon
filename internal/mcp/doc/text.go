package doc

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rafritts/veratheon-tyrant/internal/extract"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
)

// maxPagesShown is the most pages an outline names.
const maxPagesShown = 30

// window takes lines from..to (1-based) within the budget a note read has
// (limits.ReadLines, limits.ReadBytes). cut is set when one line alone is
// over the byte budget and only its start is shown.
func window(lines []string, from, to int) (end int, text string, cut bool) {
	var b strings.Builder
	end = from - 1
	for i := from; i <= to; i++ {
		l := lines[i-1]
		if i-from >= limits.ReadLines || (end >= from && b.Len()+len(l)+1 > limits.ReadBytes) {
			break
		}
		if b.Len()+len(l) > limits.ReadBytes {
			n := limits.ReadBytes - b.Len()
			for n > 0 && !utf8.RuneStart(l[n]) {
				n--
			}
			l, cut = l[:n], true
		}
		if i > from {
			b.WriteByte('\n')
		}
		b.WriteString(l)
		end = i
		if cut {
			break
		}
	}
	return end, b.String(), cut
}

// outline is how a long text is shown before its first part: its headings
// (a docx or Markdown), else its pages (a PDF), each with the lines it
// spans. "" when the text has neither.
func outline(text string, lines []string) string {
	if hs := markdown.Outline(text); len(hs) > 0 {
		return strings.Join(markdown.RenderOutline(hs, "  "), "\n")
	}
	type page struct{ n, from int }
	var pages []page
	for i, l := range lines {
		if n, ok := extract.IsPageMark(l); ok {
			pages = append(pages, page{n, i + 1})
		}
	}
	if len(pages) == 0 {
		return ""
	}
	var out []string
	for i, p := range pages {
		if i == maxPagesShown {
			out = append(out, fmt.Sprintf("  … %d more pages, from line %d", len(pages)-i, p.from))
			break
		}
		to := len(lines)
		if i+1 < len(pages) {
			to = pages[i+1].from - 1
		}
		out = append(out, fmt.Sprintf("  page %d · lines %s", p.n, lineRange(p.from, to)))
	}
	return strings.Join(out, "\n")
}

// lineRange is "21-34", or "21" for one line, as the lines argument takes it.
func lineRange(from, to int) string {
	if from == to {
		return strconv.Itoa(from)
	}
	return strconv.Itoa(from) + "-" + strconv.Itoa(to)
}

// parseLines reads the lines argument: "21-34", "21", "21-" (to the end).
func parseLines(s string) (from, to int, ok bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), "–", "-")
	a, b, ranged := strings.Cut(s, "-")
	from, err := strconv.Atoi(strings.TrimSpace(a))
	if err != nil || from < 1 {
		return 0, 0, false
	}
	if !ranged {
		return from, from, true
	}
	if strings.TrimSpace(b) == "" {
		return from, 0, true
	}
	to, err = strconv.Atoi(strings.TrimSpace(b))
	if err != nil || to < from {
		return 0, 0, false
	}
	return from, to, true
}
