package record

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// A change log gives back every row written, in order and value for value,
// whether it stayed in memory, went to disk, or was written straight to
// disk for being large; and a statement taken back is forgotten.
func TestChangeLogGivesBackWhatWasWritten(t *testing.T) {
	l := newChangeLog()
	defer l.close()
	l.cols["t"] = []columnsFrom{{from: 0, names: []string{"id", "v", "b", "f", "n"}, keyCols: []int{0}}}
	l.tables, l.tableAt = []string{"t"}, map[string]int{"t": 0}
	var want []event
	row := func(i int) event {
		v := any(fmt.Sprintf("value %d", i))
		if i%500 == 7 {
			v = strings.Repeat("w", spillBytes+i) // past what stays in memory
		}
		e := event{stmt: i / 100, op: opInsert, table: "t", rowid: int64(i), newRowID: int64(i),
			new: []any{int64(i), v, []byte{byte(i), 0, 255}, float64(i) / 3, nil}}
		if i%3 == 1 {
			e.op, e.old = opUpdate, []any{int64(i), "old", []byte{}, -1.5, nil}
		}
		return e
	}
	for i := range 3000 {
		e := row(i)
		if err := l.write(e); err != nil {
			t.Fatal(err)
		}
		want = append(want, e)
	}
	if l.f == nil || l.onDisk == 0 {
		t.Fatal("3000 rows and large values stayed in memory")
	}
	// A statement that failed: its rows are forgotten, on disk and in memory.
	m := l.mark()
	for i := 3000; i < 3600; i++ {
		if err := l.write(row(i)); err != nil {
			t.Fatal(err)
		}
	}
	l.truncate(m)
	if l.Len() != 3000 {
		t.Fatalf("%d rows after taking a statement back", l.Len())
	}
	got := 0
	err := l.Each(func(c rowChange) error {
		w := want[got]
		got++
		if c.table != "t" || c.op != w.op || c.rowid != w.rowid || c.stmt != w.stmt || !reflect.DeepEqual(c.names, []string{"id", "v", "b", "f", "n"}) {
			return fmt.Errorf("row %d: %+v", got-1, c)
		}
		if !sameValues(c.new, w.new) || !sameValues(c.old, w.old) {
			return fmt.Errorf("row %d values differ", got-1)
		}
		return nil
	})
	if err != nil || got != 3000 {
		t.Fatalf("read %d: %v", got, err)
	}
	// Reading from a mark reads only what follows it.
	half := 0
	l2 := newChangeLog()
	defer l2.close()
	l2.cols, l2.tables, l2.tableAt = l.cols, l.tables, l.tableAt
	for i := range 10 {
		_ = l2.write(row(i))
	}
	m2 := l2.mark()
	for i := 10; i < 15; i++ {
		_ = l2.write(row(i))
	}
	_ = l2.eachFrom(m2, func(c rowChange) error { half++; return nil })
	if half != 5 {
		t.Fatalf("from the mark: %d rows", half)
	}
}

func sameValues(a, b []any) bool {
	if len(a) != len(b) || (a == nil) != (b == nil) {
		return false
	}
	for i := range a {
		x, xb := a[i].([]byte)
		y, yb := b[i].([]byte)
		if xb || yb {
			if !xb || !yb || !bytes.Equal(x, y) {
				return false
			}
			continue
		}
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
