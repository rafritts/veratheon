package note

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Reading the file note op=load takes: JSON lines, one note per line,
// {"path", "title"?, "body", "sources"?}. Each line is checked by the same
// field checks note op=write uses (fields.go); a line that fails is a
// problem named by its line, and reading goes on, so one answer names every
// kind of problem in the file.

// loadItem is one line of the file, checked.
type loadItem struct {
	line      int
	path      string
	title     string
	titleSent bool
	body      string
	sources   []string
}

// loadLine is a line as sent. Pointers tell a field left out from one
// sent empty.
type loadLine struct {
	Path    *string  `json:"path"`
	Title   *string  `json:"title"`
	Body    *string  `json:"body"`
	Sources []string `json:"sources"`
}

// readLoad reads every line. bad are the lines that cannot be loaded, as
// "line N: why"; over says the file holds more notes than one load carries
// (reading stops there).
func readLoad(r io.Reader, into string) (items []loadItem, bad []string, over bool, err error) {
	br := bufio.NewReaderSize(r, 64<<10)
	for n := 1; ; n++ {
		raw, rerr := br.ReadBytes('\n')
		if rerr != nil && !errors.Is(rerr, io.EOF) {
			return nil, nil, false, obs.E(obs.StoreUnreachable, "read an uploaded file", rerr)
		}
		if n == 1 {
			raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if len(items)+len(bad) >= limits.LoadNotes {
				return items, bad, true, nil
			}
			it, why := checkLine(raw, n, into)
			if why != "" {
				bad = append(bad, "line "+strconv.Itoa(n)+": "+why)
			} else {
				items = append(items, it)
			}
		}
		if errors.Is(rerr, io.EOF) {
			return items, bad, false, nil
		}
	}
}

func checkLine(raw []byte, n int, into string) (loadItem, string) {
	var l loadLine
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return loadItem{}, lineError(err)
	}
	if dec.More() {
		return loadItem{}, "more than one JSON object on the line; put each note on a line of its own"
	}
	it := loadItem{line: n}
	if l.Path == nil || strings.TrimSpace(*l.Path) == "" {
		return it, "path is required"
	}
	if l.Body == nil {
		return it, "body is required"
	}
	var err error
	if it.path, err = itempath.Clean("path", into+strings.TrimLeft(strings.TrimSpace(*l.Path), "/")); err != nil {
		return it, fieldError(err)
	}
	if l.Title != nil {
		it.title, it.titleSent = strings.TrimSpace(*l.Title), true
		if err := checkTitle("title", it.title); err != nil {
			return it, fieldError(err)
		}
	}
	it.body = *l.Body
	if err := checkBody("body", it.body); err != nil {
		return it, fieldError(err)
	}
	if it.sources, err = cleanSources("sources", l.Sources); err != nil {
		return it, fieldError(err)
	}
	if !it.titleSent {
		it.title = firstHeading(it.body)
	}
	return it, ""
}

// fieldError words a field check's refusal for a line: "path is longer
// than 512 bytes".
func fieldError(err error) string {
	var e *obs.Error
	if errors.As(err, &e) {
		return strings.TrimPrefix(e.Msg, "argument ")
	}
	return err.Error()
}

func lineError(err error) string {
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syn):
		return "not a JSON object: " + syn.Error()
	case errors.As(err, &typ):
		want := "a string"
		if typ.Field == "sources" {
			want = "a list of strings"
		}
		return typ.Field + " must be " + want
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		return "unknown key " + strings.TrimPrefix(err.Error(), "json: unknown field ") + "; a line holds path, title, body and sources"
	}
	return "not a JSON object of path, title, body and sources"
}
