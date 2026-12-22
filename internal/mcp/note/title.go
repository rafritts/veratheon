package note

import (
	"strings"
	"unicode"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
)

// slug makes a note name from a title: lower case, words joined by "-".
func slug(title string) string {
	var b strings.Builder
	dash := false
	n := 0
	for _, r := range strings.ToLower(title) {
		if n >= 60 {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
				n++
			}
			b.WriteRune(r)
			n++
			dash = false
			continue
		}
		dash = true
	}
	return b.String()
}

// firstHeading is the text of the first Markdown heading, for a note sent
// without a title.
func firstHeading(body string) string {
	for _, h := range markdown.Outline(body) {
		return h.Text
	}
	return ""
}
