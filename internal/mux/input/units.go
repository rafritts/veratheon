// Package input splits terminal input into units that must reach the
// program whole: escape sequences and multi-byte UTF-8 characters
// are never split across tmux send-keys commands.
package input

import "unicode/utf8"

const (
	esc       = 0x1b
	maxString = 1 << 16
)

func seqEndBytes(b []byte, i int) int {
	n := len(b)
	step := func(j int) int {
		_, sz := utf8.DecodeRune(b[j:])
		if sz <= 0 {
			return j + 1
		}
		return j + sz
	}
	if i+1 < n && b[i+1] == esc {
		i++
	}
	j := i + 1
	if j >= n {
		return j
	}
	c := b[j]
	if c == '[' {
		j++
		if j < n && b[j] == 'M' {
			j++
			for k := 0; k < 3 && j < n; k++ {
				j = step(j)
			}
			return j
		}
		for j < n {
			d := b[j]
			if d >= 0x20 && d <= 0x3f {
				j++
				continue
			}
			if d >= 0x40 && d <= 0x7e {
				return j + 1
			}
			return j
		}
		return j
	}
	if c == 'O' {
		j++
		if j < n && b[j] >= 0x20 && b[j] <= 0x7e {
			return j + 1
		}
		return j
	}
	if c == ']' || c == 'P' || c == '_' || c == '^' || c == 'X' {
		j++
		limit := min(n, i+maxString)
		for j < limit {
			d := b[j]
			if d == 0x07 {
				return j + 1
			}
			if d == esc {
				if j+1 < n && b[j+1] == '\\' {
					return j + 2
				}
				return j
			}
			j = step(j)
		}
		return j
	}
	if c == esc {
		return j
	}
	return step(j)
}

// ByteChunks splits raw bytes into slices of at most max bytes, cutting only
// between escape sequences and whole UTF-8 runes.
func ByteChunks(buf []byte, max int) [][]byte {
	if max <= 0 {
		max = 1024
	}
	var ends []int
	for i := 0; i < len(buf); {
		if buf[i] == esc {
			i = seqEndBytes(buf, i)
		} else {
			_, sz := utf8.DecodeRune(buf[i:])
			if sz <= 0 {
				sz = 1
			}
			i += sz
		}
		ends = append(ends, i)
	}
	var out [][]byte
	start, last := 0, 0
	for _, end := range ends {
		if end-start > max && last > start {
			out = append(out, buf[start:last])
			start = last
		}
		last = end
	}
	if last > start {
		out = append(out, buf[start:last])
	}
	return out
}

// Piece is one send-keys command payload: either raw Hex bytes (-H) or
// literal printable Text (-l).
type Piece struct {
	Hex  []byte
	Text string
}

func isCtl(b byte) bool { return b < 0x20 || b == 0x7f }

// PlanText turns typed UTF-8 text into an ordered slice of Pieces so control
// bytes and escape sequences go whole via send-keys -H and printable runs go
// via send-keys -l without ever splitting a rune.
func PlanText(text string, maxBytes, maxRunes int) []Piece {
	if maxBytes <= 0 {
		maxBytes = 1024
	}
	if maxRunes <= 0 {
		maxRunes = 1000
	}
	b := []byte(text)
	var out []Piece
	var ctlBuf []byte
	flush := func() {
		if len(ctlBuf) == 0 {
			return
		}
		for _, ch := range ByteChunks(ctlBuf, maxBytes) {
			cp := make([]byte, len(ch))
			copy(cp, ch)
			out = append(out, Piece{Hex: cp})
		}
		ctlBuf = ctlBuf[:0]
	}
	for i := 0; i < len(b); {
		if b[i] == esc {
			j := seqEndBytes(b, i)
			ctlBuf = append(ctlBuf, b[i:j]...)
			i = j
			continue
		}
		if isCtl(b[i]) {
			j := i + 1
			for j < len(b) && isCtl(b[j]) && b[j] != esc {
				j++
			}
			ctlBuf = append(ctlBuf, b[i:j]...)
			i = j
			continue
		}
		flush()
		j := i
		for j < len(b) && !isCtl(b[j]) {
			_, sz := utf8.DecodeRune(b[j:])
			if sz <= 0 {
				sz = 1
			}
			j += sz
		}
		runes := []rune(string(b[i:j]))
		for k := 0; k < len(runes); k += maxRunes {
			end := min(k+maxRunes, len(runes))
			out = append(out, Piece{Text: string(runes[k:end])})
		}
		i = j
	}
	flush()
	return out
}
