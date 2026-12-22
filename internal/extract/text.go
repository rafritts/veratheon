package extract

import (
	"bytes"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// plain takes text as it is: UTF-8, line ends made \n, at most MaxText.
func plain(r io.Reader) Result {
	raw, err := io.ReadAll(io.LimitReader(r, MaxText+1))
	if err != nil {
		return none("the bytes could not be read for extraction")
	}
	cut := len(raw) > MaxText
	if cut {
		raw = raw[:MaxText]
		for len(raw) > 0 && !utf8.FullRune(raw[lastRuneStart(raw):]) {
			raw = raw[:lastRuneStart(raw)]
		}
	}
	if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		return none("the file is not UTF-8 text")
	}
	var c capped
	c.write(strings.ReplaceAll(string(raw), "\r\n", "\n"))
	c.cut = c.cut || cut
	return c.result("the file holds no text")
}

func lastRuneStart(b []byte) int {
	i := len(b) - 1
	for i > 0 && !utf8.RuneStart(b[i]) {
		i--
	}
	return i
}

// capped collects text up to MaxText and remembers whether more was cut.
type capped struct {
	b   strings.Builder
	cut bool
}

func (c *capped) write(s string) {
	if c.cut {
		return
	}
	if room := MaxText - c.b.Len(); len(s) > room {
		for room > 0 && !utf8.RuneStart(s[room]) {
			room--
		}
		s, c.cut = s[:room], true
	}
	c.b.WriteString(s)
}

func (c *capped) full() bool { return c.cut }

// result is the text collected; empty when only white space was found.
func (c *capped) result(empty string) Result {
	text := strings.TrimRight(c.b.String(), " \t\n")
	if strings.TrimSpace(text) == "" {
		return none(empty)
	}
	res := Result{Text: text, OK: true}
	if c.cut {
		res.Note = "cut at " + mb(MaxText) + " of text"
	}
	return res
}

// readerAt gives random access to the bytes: r itself when it already has
// them in memory, otherwise a temporary file it is copied to, removed by
// done. Large files are never held in memory.
func readerAt(r io.Reader, size int64) (io.ReaderAt, func(), error) {
	if br, ok := r.(*bytes.Reader); ok {
		return br, func() {}, nil
	}
	f, err := os.CreateTemp("", "vth-extract-*")
	if err != nil {
		return nil, nil, err
	}
	done := func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}
	n, err := io.Copy(f, io.LimitReader(r, size))
	if err != nil || n != size {
		done()
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, nil, err
	}
	return f, done, nil
}
