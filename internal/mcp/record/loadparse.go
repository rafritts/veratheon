package record

import (
	"bufio"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

// Reading a file to load, one record at a time: CSV with a header line,
// a JSON array of objects, or one JSON object per line. Values are turned
// into what the column's declared type expects, and a value that cannot
// be is a type mismatch, never stored as something else.

// record is one row of the file: its values by the file's own names.
type fileRecord struct {
	line     int // the row of data (CSV) or the item (JSON) it is, from 1
	fileLine int // CSV: the line of the file it starts on, the header being line 1
	names    []string
	values   []any // strings from CSV; JSON's own types
}

// label names the record so a bot finds it in its file without doubt:
// "row 400 (line 401 of the file)" or "row 400 (item 400 of the file)".
func (r fileRecord) label() string {
	if r.fileLine > 0 {
		return "row " + strconv.Itoa(r.line) + " (line " + strconv.Itoa(r.fileLine) + " of the file)"
	}
	return "row " + strconv.Itoa(r.line) + " (item " + strconv.Itoa(r.line) + " of the file)"
}

type recordReader interface {
	next() (fileRecord, bool, error)
}

// badFile is a file that cannot be read as the format at all.
type badFile struct{ why string }

func (b badFile) Error() string { return b.why }

func newRecordReader(r io.Reader, format string) (recordReader, string, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	if format == "" {
		format = "csv"
		for {
			c, err := br.Peek(1)
			if err != nil {
				break
			}
			if c[0] == ' ' || c[0] == '\n' || c[0] == '\r' || c[0] == '\t' || c[0] == 0xEF || c[0] == 0xBB || c[0] == 0xBF {
				_, _ = br.ReadByte()
				continue
			}
			if c[0] == '[' || c[0] == '{' {
				format = "json"
			}
			break
		}
	}
	if format == "json" {
		dec := json.NewDecoder(br)
		dec.UseNumber()
		return &jsonRecords{dec: dec}, format, nil
	}
	cr := csv.NewReader(br)
	cr.ReuseRecord = false
	cr.FieldsPerRecord = 0
	header, err := cr.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, format, badFile{"the file is empty: a CSV file starts with a line naming the columns"}
		}
		return nil, format, badFile{"the first line could not be read as CSV: " + err.Error()}
	}
	for i := range header {
		header[i] = strings.TrimSpace(strings.TrimPrefix(header[i], "\ufeff"))
	}
	return &csvRecords{r: cr, header: header, line: 1}, format, nil
}

type csvRecords struct {
	r      *csv.Reader
	header []string
	line   int
}

func (c *csvRecords) next() (fileRecord, bool, error) {
	rec, err := c.r.Read()
	c.line++
	if errors.Is(err, io.EOF) {
		return fileRecord{}, false, nil
	}
	if err != nil {
		var pe *csv.ParseError
		if errors.As(err, &pe) && errors.Is(pe.Err, csv.ErrFieldCount) {
			return fileRecord{}, false, badFile{"line " + strconv.Itoa(pe.Line) + " has " + strconv.Itoa(len(rec)) +
				" fields, but the header names " + strconv.Itoa(len(c.header))}
		}
		return fileRecord{}, false, badFile{"line " + strconv.Itoa(c.line) + " is not valid CSV: " + err.Error()}
	}
	vals := make([]any, len(rec))
	for i, v := range rec {
		vals[i] = v
	}
	at, _ := c.r.FieldPos(0)
	return fileRecord{line: c.line - 1, fileLine: at, names: c.header, values: vals}, true, nil
}

type jsonRecords struct {
	dec     *json.Decoder
	started bool
	array   bool
	item    int
}

func (j *jsonRecords) next() (fileRecord, bool, error) {
	if !j.started {
		j.started = true
		t, err := j.dec.Token()
		if err != nil {
			return fileRecord{}, false, badFile{"the file is not JSON: " + err.Error()}
		}
		switch t {
		case json.Delim('['):
			j.array = true
		case json.Delim('{'):
			// One object per line: this token opened the first.
			return j.object(true)
		default:
			return fileRecord{}, false, badFile{"a JSON file must be an array of objects, or one object per line"}
		}
	}
	if j.array && !j.dec.More() {
		return fileRecord{}, false, nil
	}
	if !j.array {
		t, err := j.dec.Token()
		if errors.Is(err, io.EOF) {
			return fileRecord{}, false, nil
		}
		if err != nil || t != json.Delim('{') {
			return fileRecord{}, false, badFile{"item " + strconv.Itoa(j.item+1) + " is not a JSON object"}
		}
		return j.object(true)
	}
	return j.object(false)
}

// object reads one object; opened says its { was already read.
func (j *jsonRecords) object(opened bool) (fileRecord, bool, error) {
	j.item++
	bad := func() (fileRecord, bool, error) {
		return fileRecord{}, false, badFile{"item " + strconv.Itoa(j.item) + " is not a JSON object of column names and values"}
	}
	if !opened {
		if t, err := j.dec.Token(); err != nil || t != json.Delim('{') {
			return bad()
		}
	}
	rec := fileRecord{line: j.item}
	for j.dec.More() {
		t, err := j.dec.Token()
		if err != nil {
			return bad()
		}
		name, ok := t.(string)
		if !ok {
			return bad()
		}
		var raw json.RawMessage
		if err := j.dec.Decode(&raw); err != nil {
			return bad()
		}
		v, err := sqlValue(raw)
		if err != nil || (len(raw) > 0 && raw[0] == '[') {
			v = string(raw) // a nested list is stored as its JSON text
		}
		rec.names = append(rec.names, name)
		rec.values = append(rec.values, v)
	}
	if t, err := j.dec.Token(); err != nil || t != json.Delim('}') {
		return bad()
	}
	return rec, true, nil
}

// affinity is SQLite's type affinity for a declared column type.
func affinity(declared string) string {
	t := strings.ToUpper(declared)
	switch {
	case strings.Contains(t, "INT"):
		return "INTEGER"
	case strings.Contains(t, "CHAR"), strings.Contains(t, "CLOB"), strings.Contains(t, "TEXT"):
		return "TEXT"
	case t == "" || strings.Contains(t, "BLOB"):
		return "BLOB"
	case strings.Contains(t, "REAL"), strings.Contains(t, "FLOA"), strings.Contains(t, "DOUB"):
		return "REAL"
	}
	return "NUMERIC"
}

// convert turns a file's value into what the column expects. fromCSV
// says the value is text from a CSV field, where empty means NULL. A
// mismatch is said in a bot's words.
func convert(v any, aff string, fromCSV bool) (any, string) {
	s, isText := v.(string)
	if isText && fromCSV && s == "" {
		return nil, ""
	}
	switch aff {
	case "INTEGER", "REAL":
		if !isText {
			return v, ""
		}
		t := strings.TrimSpace(s)
		if i, err := strconv.ParseInt(t, 10, 64); err == nil && aff == "INTEGER" {
			return i, ""
		}
		if f, err := strconv.ParseFloat(t, 64); err == nil {
			return f, ""
		}
		want := "a whole number"
		if aff == "REAL" {
			want = "a number"
		}
		return nil, "wants " + want + ", got " + literal(s, 30)
	case "NUMERIC":
		if isText {
			t := strings.TrimSpace(s)
			if i, err := strconv.ParseInt(t, 10, 64); err == nil {
				return i, ""
			}
			if f, err := strconv.ParseFloat(t, 64); err == nil {
				return f, ""
			}
		}
	case "BLOB":
		if isText && fromCSV && strings.HasPrefix(s, `\x`) {
			if b, err := hex.DecodeString(s[2:]); err == nil {
				return b, ""
			}
		}
	}
	return v, ""
}
