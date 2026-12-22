package record

import (
	"sort"
	"strconv"
	"strings"
)

// The rows a call leaves behind, per table: what each changed row is once
// every statement has run. A row added and changed again is one row; a
// row whose key changed is the same row under its new key; a row removed
// and added again under the same key (a REPLACE) was not removed.

type finalRow struct {
	key    string // as a bot reads it: id=42
	values map[string]any
}

type tableFinal struct {
	table   string
	rows    []finalRow // still there, in the order first changed
	removed []string   // keys of rows that were there before and are gone
	added   int        // rows added less rows removed
}

// finalRows reads the log once and keeps the rows of the tables in only,
// those a table Rule is on, with only the columns a Rule names (keys of
// only[table], in lower case): what the Rules read. hold is told the
// bytes each kept row takes, and may refuse them.
func finalRows(changes *changeLog, only map[string]map[string]bool, hold func(int64) error) ([]tableFinal, error) {
	type state struct {
		existed bool // the row was there before the call
		moved   bool // its key changed: it lives on under another key
		vals    []any
		names   []string
		order   int
	}
	var out []tableFinal
	byTable := map[string]map[string]*state{}
	tableAt := map[string]int{}
	n := 0
	kept := func(c rowChange, vals []any) ([]string, []any, error) {
		cols := only[c.table]
		var names []string
		out := []any{} // not nil: a kept row with no column a Rule names is still there
		size := int64(len(c.table) + 64)
		for i, name := range c.names {
			if i < len(vals) && cols[strings.ToLower(name)] {
				names = append(names, name)
				out = append(out, vals[i])
				size += int64(len(name)+32) + int64(valuesSize(vals[i:i+1]))
			}
		}
		return names, out, hold(size)
	}
	err := changes.Each(func(c rowChange) error {
		if only[c.table] == nil {
			return nil
		}
		m, ok := byTable[c.table]
		if !ok {
			m = map[string]*state{}
			byTable[c.table] = m
			tableAt[c.table] = len(out)
			out = append(out, tableFinal{table: c.table})
		}
		get := func(k string, existed bool) *state {
			st, ok := m[k]
			if !ok {
				n++
				st = &state{existed: existed, order: n}
				m[k] = st
			}
			return st
		}
		t := &out[tableAt[c.table]]
		switch c.op {
		case opInsert:
			st := get(keyText(c, c.new), false)
			names, vals, err := kept(c, c.new)
			if err != nil {
				return err
			}
			st.vals, st.names, st.moved = vals, names, false
			t.added++
		case opDelete:
			st := get(keyText(c, c.old), true)
			st.vals = nil
			t.added--
		default:
			oldKey, newKey := keyText(c, c.old), keyText(c, c.new)
			old := get(oldKey, true)
			if newKey != oldKey {
				nw := get(newKey, false)
				nw.existed = nw.existed || old.existed
				old.vals, old.moved = nil, true
				old = nw
			}
			names, vals, err := kept(c, c.new)
			if err != nil {
				return err
			}
			old.vals, old.names, old.moved = vals, names, false
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for table, m := range byTable {
		t := &out[tableAt[table]]
		type keyed struct {
			k  string
			st *state
		}
		list := make([]keyed, 0, len(m))
		for k, st := range m {
			list = append(list, keyed{k, st})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].st.order < list[j].st.order })
		for _, e := range list {
			switch {
			case e.st.vals != nil:
				vals := make(map[string]any, len(e.st.names))
				for i, name := range e.st.names {
					if i < len(e.st.vals) {
						vals[name] = e.st.vals[i]
					}
				}
				t.rows = append(t.rows, finalRow{key: e.k, values: vals})
			case e.st.existed && !e.st.moved:
				t.removed = append(t.removed, e.k)
			}
		}
	}
	return out, nil
}

// keyText is a changed row's key as a bot reads it, taken from vals.
func keyText(c rowChange, vals []any) string {
	if len(c.keyCols) == 0 {
		return "rowid=" + strconv.FormatInt(c.rowid, 10)
	}
	k := c
	k.op, k.new, k.old = opInsert, vals, nil
	return k.keyText()
}
