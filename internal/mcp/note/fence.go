package note

import (
	"regexp"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// A write whose text carries a line of a read's frame (answer.Fence), or
// begins with a read's header line, is refused: the wrapper is never
// content.

// readHeader is the first line of a note read.
var readHeader = regexp.MustCompile(`^note \S+ · version \d+[ ,]`)

// wrapperIn reports the first line of a read's wrapper that text carries:
// a marker line anywhere, or a read's header as its first line.
func wrapperIn(text string) (string, bool) {
	lines := strings.Split(text, "\n")
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, answer.FenceMark+" ") && (strings.Contains(t, " text") || strings.Contains(t, "end of")) {
			return t, true
		}
	}
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if readHeader.MatchString(strings.TrimSpace(l)) {
			return strings.TrimSpace(l), true
		}
		break
	}
	return "", false
}

// refuseWrapper is the Build error for text carrying a read's wrapper.
// arg names the argument it came in.
func refuseWrapper(arg, text string) error {
	if _, ok := wrapperIn(text); !ok {
		return nil
	}
	return obs.E(obs.BadRequest, "argument "+arg+" holds a line of a read's wrapper (its "+answer.FenceMark+
		" marker lines or its first line, note <path> · version …), which frames a note's text and is not part of it. Send only the text between the "+
		answer.FenceMark+" lines; nothing was changed", nil)
}
