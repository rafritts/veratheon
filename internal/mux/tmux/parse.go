package tmux

import (
	"bytes"
	"strings"
)

// FieldsFormat returns the -F format string for names using tmux's #{q:...}
// quoting so every field parses identically across tmux 3.4–3.8+.
func FieldsFormat(names []string) string {
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = "#{q:" + n + "}"
	}
	return strings.Join(parts, " ")
}

func isOct(b byte) bool { return b >= '0' && b <= '7' }

// ParseFields decodes rows printed with FieldsFormat. Empty lines are skipped.
func ParseFields(b []byte) [][]string {
	var rows [][]string
	var row []string
	var field []byte
	lineLen := 0
	endField := func() {
		row = append(row, string(field))
		field = field[:0]
	}
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c == '\n' {
			if lineLen > 0 {
				endField()
				rows = append(rows, row)
			}
			row = nil
			field = field[:0]
			lineLen = 0
			continue
		}
		lineLen++
		if c == ' ' {
			endField()
			continue
		}
		if c != '\\' || i+1 >= len(b) {
			field = append(field, c)
			continue
		}
		n := b[i+1]
		if n == '\\' && i+2 < len(b) && b[i+2] == '$' {
			field = append(field, '$')
			i += 2
		} else if isOct(n) && i+3 < len(b) && isOct(b[i+2]) && isOct(b[i+3]) {
			field = append(field, ((n-'0')<<6)|((b[i+2]-'0')<<3)|(b[i+3]-'0'))
			i += 3
		} else {
			switch n {
			case 'a':
				field = append(field, '\a')
			case 'b':
				field = append(field, '\b')
			case 'f':
				field = append(field, '\f')
			case 'n':
				field = append(field, '\n')
			case 'r':
				field = append(field, '\r')
			case 't':
				field = append(field, '\t')
			case 'v':
				field = append(field, '\v')
			default:
				field = append(field, n)
			}
			i++
		}
		lineLen++
	}
	if lineLen > 0 {
		endField()
		rows = append(rows, row)
	}
	return rows
}

// OutputFrame is a decoded %output or %extended-output header with still-escaped payload.
type OutputFrame struct {
	Pane string
	Data []byte
}

// ParseOutput parses a tmux control-mode %output or %extended-output line.
func ParseOutput(line []byte) (OutputFrame, bool) {
	if len(line) == 0 || line[0] != '%' {
		return OutputFrame{}, false
	}
	if bytes.HasPrefix(line, []byte("%output ")) {
		rest := line[8:]
		sp := bytes.IndexByte(rest, ' ')
		if sp < 0 {
			return OutputFrame{}, false
		}
		return OutputFrame{Pane: string(rest[:sp]), Data: rest[sp+1:]}, true
	}
	if bytes.HasPrefix(line, []byte("%extended-output ")) {
		rest := line[17:]
		sp := bytes.IndexByte(rest, ' ')
		sep := bytes.Index(rest, []byte(" : "))
		if sp < 0 || sep < 0 {
			return OutputFrame{}, false
		}
		return OutputFrame{Pane: string(rest[:sp]), Data: rest[sep+3:]}, true
	}
	return OutputFrame{}, false
}

// UnescapeOctal decodes tmux %output octal escapes (\ooo) into raw bytes.
func UnescapeOctal(b []byte) []byte {
	if bytes.IndexByte(b, '\\') < 0 {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == '\\' && i+3 < len(b) && isOct(b[i+1]) && isOct(b[i+2]) && isOct(b[i+3]) {
			out = append(out, ((b[i+1]-'0')<<6)|((b[i+2]-'0')<<3)|(b[i+3]-'0'))
			i += 3
		} else {
			out = append(out, b[i])
		}
	}
	return out
}
