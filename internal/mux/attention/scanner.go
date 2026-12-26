// Package attention watches owned tmux sessions via ignore-size control
// clients to detect when a session wants the owner (terminal bell, OSC
// 9/777/99 notifications including tmux DCS passthrough, or an agent finishing
// sustained output followed by quiet).
package attention

import (
	"bytes"
	"regexp"
	"strings"
)

const strMax = 4096

var (
	conEmuNumRe   = regexp.MustCompile(`^\d+(;|$)`)
	osc99IgnoreRe = regexp.MustCompile(`(^|:)(p=\?|p=close|d=0)(:|$)`)
	osc99Base64Re = regexp.MustCompile(`(^|:)e=1(:|$)`)
	spaceRe       = regexp.MustCompile(`\s+`)
)

// Event is a terminal attention trigger parsed from raw pane output.
type Event struct {
	Kind string // "bell" or "notify"
	Text string
}

func cleanOSC(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(spaceRe.ReplaceAllString(b.String(), " "))
	if r := []rune(out); len(r) > 200 {
		out = string(r[:200])
	}
	return out
}

// OSCNotification classifies an OSC payload into a notify Event, or ok=false.
func OSCNotification(payload string) (Event, bool) {
	num, rest, _ := strings.Cut(payload, ";")
	switch num {
	case "9":
		if conEmuNumRe.MatchString(rest) {
			return Event{}, false
		}
		return Event{Kind: "notify", Text: cleanOSC(rest)}, true
	case "777":
		parts := strings.Split(rest, ";")
		if len(parts) == 0 || parts[0] != "notify" {
			return Event{}, false
		}
		title := ""
		if len(parts) > 1 {
			title = cleanOSC(parts[1])
		}
		body := ""
		if len(parts) > 2 {
			body = cleanOSC(strings.Join(parts[2:], ";"))
		}
		text := title
		if title != "" && body != "" {
			text = title + ": " + body
		} else if body != "" {
			text = body
		}
		return Event{Kind: "notify", Text: text}, true
	case "99":
		meta, body, _ := strings.Cut(rest, ";")
		if osc99IgnoreRe.MatchString(meta) {
			return Event{}, false
		}
		if osc99Base64Re.MatchString(meta) {
			return Event{Kind: "notify"}, true
		}
		return Event{Kind: "notify", Text: cleanOSC(body)}, true
	default:
		return Event{}, false
	}
}

// Scanner scans raw VT output chunks for bells and OSC notifications across chunks.
type Scanner struct {
	on  func(Event)
	st  int
	buf []byte
	dcs bool
}

// NewScanner constructs a stateful VT scanner calling on for each event.
func NewScanner(on func(Event)) *Scanner {
	return &Scanner{on: on}
}

func (s *Scanner) keep(c byte) {
	if len(s.buf) < strMax {
		s.buf = append(s.buf, c)
	}
}

func (s *Scanner) take() []byte {
	b := s.buf
	s.buf = nil
	return b
}

// Push feeds raw terminal bytes into the scanner.
func (s *Scanner) Push(data []byte) {
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch s.st {
		case 0:
			if c == 0x07 {
				s.on(Event{Kind: "bell"})
			} else if c == 0x1b {
				s.st = 1
			}
		case 1:
			switch c {
			case ']':
				s.st = 2
				s.take()
			case 'P':
				s.st = 4
				s.dcs = true
				s.take()
			case '_', '^', 'X', 'k':
				s.st = 4
				s.dcs = false
				s.take()
			case 0x1b:
				s.st = 1
			default:
				s.st = 0
			}
		case 2:
			if c == 0x07 {
				s.st = 0
				s.emitOSC()
			} else if c == 0x1b {
				s.st = 3
			} else if c == 0x18 || c == 0x1a {
				s.st = 0
				s.take()
			} else {
				s.keep(c)
			}
		case 3:
			if c == '\\' {
				s.st = 0
				s.emitOSC()
			} else {
				s.take()
				s.st = 1
				i--
			}
		case 4:
			if c == 0x1b {
				s.st = 5
			} else if c == 0x18 || c == 0x1a {
				s.st = 0
				s.take()
			} else {
				s.keep(c)
			}
		case 5:
			if c == '\\' {
				s.st = 0
				s.emitStr()
			} else if c == 0x1b {
				s.keep(0x1b)
				if s.dcs {
					s.st = 4
				}
			} else {
				s.keep(0x1b)
				s.keep(c)
				s.st = 4
			}
		}
	}
}

func (s *Scanner) emitOSC() {
	if ev, ok := OSCNotification(string(s.take())); ok {
		s.on(ev)
	}
}

func (s *Scanner) emitStr() {
	b := s.take()
	if s.dcs && bytes.HasPrefix(b, []byte("tmux;")) {
		inner := NewScanner(s.on)
		inner.Push(b[5:])
		inner.Push([]byte{0x1b, '\\'})
	}
}
