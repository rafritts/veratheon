// Package agenthub manages the live command channel between MCP agents and
// connected browser views, device state, ask/confirm tap queues, held shows,
// session labels/keys, line-cleanliness tracking, and host Grant switches.
package agenthub

import (
	"strings"
	"time"
	"unicode"
)

const pasteEnd = "\x1b[201~"

// LineState records whether a session's input line is known clean, held by the
// owner, or holds an agent draft.
type LineState struct {
	State string // "clean", "owner", "agent"
	Tail  string
	At    time.Time
}

// NextLine tracks whether a terminal input line is clean, owner-held, or agent-held.
func NextLine(prev *LineState, text, by string) *LineState {
	if text == "" {
		return prev
	}
	was := ""
	tail0 := ""
	if prev != nil {
		was = prev.State
		tail0 = prev.Tail
	}
	last := text[len(text)-1:]
	before := tail0
	if len(text) > 1 {
		before = text[len(text)-2 : len(text)-1]
	}
	state := "owner"
	if by == "agent" {
		state = "agent"
	}
	if last == "\r" && before != `\` && before != "\x1b" && !openPaste(text) {
		state = "clean"
	}
	if state == "agent" && was == "owner" {
		state = "owner"
	}
	return &LineState{State: state, Tail: last, At: time.Now()}
}

func openPaste(text string) bool {
	start := strings.LastIndex(text, "\x1b[200~")
	if start < 0 {
		return false
	}
	return strings.Index(text[start:], pasteEnd) < 0
}

// RawLine marks raw binary input as owner-held.
func RawLine(prev *LineState) *LineState {
	tail := ""
	if prev != nil {
		tail = prev.Tail
	}
	return &LineState{State: "owner", Tail: tail, At: time.Now()}
}

// CleanText strips disallowed control/format characters and enforces max rune count.
func CleanText(v string, maxRunes int, multiline bool) (string, bool) {
	s := v
	if multiline {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
		lines := strings.Split(s, "\n")
		for i, l := range lines {
			lines[i] = strings.ReplaceAll(l, "\t", "  ")
		}
		s = strings.Join(lines, "\n")
	}
	for _, r := range s {
		if r == '\u200d' || (multiline && r == '\n') {
			continue
		}
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return "", false
		}
	}
	s = strings.TrimSpace(s)
	if s == "" || len([]rune(s)) > maxRunes {
		return "", false
	}
	return s, true
}
