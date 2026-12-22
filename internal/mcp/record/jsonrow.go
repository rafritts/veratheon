package record

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
)

// Row history keeps each row as a JSON object by column (jsonObject). To
// show a past row or to put one back, it is read back in column order and
// into the values SQLite stores: a whole number as an integer, any other
// number as a real, a {"blob_hex": …} object as a blob.

// jsonRow is one stored row: its columns in order, and their values.
type jsonRow struct {
	names []string
	vals  []any
}

func (r jsonRow) value(name string) (any, bool) {
	for i, n := range r.names {
		if n == name {
			return r.vals[i], true
		}
	}
	return nil, false
}

// encode is the row as row history keeps it, for comparing.
func (r jsonRow) encode() string { return jsonObject(r.names, r.vals) }

// decodeRow reads a stored row; "" is no row.
func decodeRow(s string) (*jsonRow, error) {
	if s == "" {
		return nil, nil
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	bad := func(err error) (*jsonRow, error) { return nil, obs.E(obs.Internal, "decode a row from history", err) }
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return bad(err)
	}
	r := &jsonRow{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return bad(err)
		}
		name, _ := t.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return bad(err)
		}
		v, err := sqlValue(raw)
		if err != nil {
			return bad(err)
		}
		r.names = append(r.names, name)
		r.vals = append(r.vals, v)
	}
	return r, nil
}

func sqlValue(raw json.RawMessage) (any, error) {
	raw = bytes.TrimSpace(raw)
	switch {
	case len(raw) == 0 || string(raw) == "null":
		return nil, nil
	case raw[0] == '"':
		var s string
		err := json.Unmarshal(raw, &s)
		return s, err
	case raw[0] == '{':
		var b struct {
			Hex string `json:"blob_hex"`
		}
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, err
		}
		return hex.DecodeString(b.Hex)
	case string(raw) == "true":
		return int64(1), nil
	case string(raw) == "false":
		return int64(0), nil
	}
	n := json.Number(raw)
	if !strings.ContainsAny(string(raw), ".eE") {
		if i, err := n.Int64(); err == nil {
			return i, nil
		}
	}
	return n.Float64()
}

// keyWhere is the WHERE clause that finds a row by a stored key: the key
// columns, or the rowid.
func keyWhere(key *jsonRow) (string, []any) {
	parts := make([]string, len(key.names))
	for i, n := range key.names {
		col := sqlquote.Name(n)
		if n == "rowid" {
			col = "rowid"
		}
		parts[i] = col + " = ?"
	}
	return strings.Join(parts, " AND "), key.vals
}

// keyOfRow is the stored key a row would have, given the names of the key
// (from another stored key of the same table). A rowid key cannot be read
// from the row and is kept as it was.
func keyOfRow(keyNames []string, row *jsonRow, rowidKey *jsonRow) *jsonRow {
	if len(keyNames) == 1 && keyNames[0] == "rowid" {
		return rowidKey
	}
	k := &jsonRow{names: keyNames, vals: make([]any, len(keyNames))}
	for i, n := range keyNames {
		k.vals[i], _ = row.value(n)
	}
	return k
}

// keyLabel is a stored key as a bot reads it: id=42.
func keyLabel(key *jsonRow) string {
	parts := make([]string, len(key.names))
	for i, n := range key.names {
		parts[i] = n + "=" + literal(key.vals[i], 24)
	}
	return strings.Join(parts, " ")
}
