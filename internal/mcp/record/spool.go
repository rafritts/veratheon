package record

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"io"
	"math"
	"os"
	"sort"
	"strconv"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// A changeLog is every row a call changed, in the order SQLite changed
// them, as the pre-update hook saw them. It is written as the rows change
// and read back as often as the call needs (its answer, its Rules, its
// row history, find's index), so a call's memory does not grow with the
// rows it changes: past spillBytes the log is on the machine's disk, in a
// file removed as soon as it is made, so nothing is left behind if the
// process stops. A load of 90,000 rows held them in memory, about three
// times the file's size, and took a 512 MB machine down with other work.
//
// Column names are not in the log: each table's columns are read after
// the statement that changed it (columns, below), and joined to its rows
// as they are read back.
type changeLog struct {
	buf     bytes.Buffer // written, not yet on disk
	f       *os.File     // nil while everything fits in buf
	onDisk  int64
	n       int
	tables  []string // in the order first changed
	tableAt map[string]int
	cols    map[string][]columnsFrom
	shapeAt int // the last statement that may have changed a table's columns, or -1
	scratch []byte
	err     error
}

// spillBytes is how much of a log stays in memory before it goes to disk.
const spillBytes = 256 << 10

// columnsFrom is a table's columns as they were after statement from.
type columnsFrom struct {
	from    int
	names   []string
	keyCols []int
}

// logMark is a point in the log to go back to.
type logMark struct {
	size int64
	n    int
}

func newChangeLog() *changeLog {
	return &changeLog{tableAt: map[string]int{}, cols: map[string][]columnsFrom{}, shapeAt: -1}
}

// Len is how many row changes the log holds.
func (l *changeLog) Len() int {
	if l == nil {
		return 0
	}
	return l.n
}

// Tables are the tables with changed rows, in the order first changed.
func (l *changeLog) Tables() []string {
	if l == nil {
		return nil
	}
	return l.tables
}

func (l *changeLog) close() {
	if l != nil && l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
}

func (l *changeLog) mark() logMark { return logMark{size: l.onDisk + int64(l.buf.Len()), n: l.n} }

// truncate forgets everything written after m: a statement that failed.
func (l *changeLog) truncate(m logMark) {
	if m.size >= l.onDisk {
		l.buf.Truncate(int(m.size - l.onDisk))
	} else {
		l.buf.Reset()
		if err := l.f.Truncate(m.size); err != nil && l.err == nil {
			l.err = err
		}
		if _, err := l.f.Seek(m.size, io.SeekStart); err != nil && l.err == nil {
			l.err = err
		}
		l.onDisk = m.size
	}
	l.n = m.n
}

// write appends one change. It runs inside the pre-update hook, so it
// never touches the connection.
func (l *changeLog) write(e event) error {
	if l.err != nil {
		return l.err
	}
	t, ok := l.tableAt[e.table]
	if !ok {
		t = len(l.tables)
		l.tableAt[e.table] = t
		l.tables = append(l.tables, e.table)
	}
	b := l.scratch[:0]
	b = binary.AppendUvarint(b, uint64(e.stmt))
	b = append(b, byte(e.op))
	b = binary.AppendUvarint(b, uint64(t))
	b = binary.AppendVarint(b, e.rowid)
	b = binary.AppendVarint(b, e.newRowID)
	var err error
	if b, err = appendValues(b, e.old); err == nil {
		b, err = appendValues(b, e.new)
	}
	if err != nil {
		l.err = err
		return err
	}
	l.n++
	if len(b) >= spillBytes {
		// A row of large values goes straight to disk, and is not kept
		// as the scratch space of the next.
		if l.err = l.spill(); l.err == nil {
			l.err = l.writeFile(b)
		}
		return l.err
	}
	l.scratch = b[:0]
	l.buf.Write(b)
	if l.buf.Len() >= spillBytes {
		l.err = l.spill()
	}
	return l.err
}

func (l *changeLog) spill() error {
	if l.f == nil {
		f, err := os.CreateTemp("", "vth-changes-*")
		if err != nil {
			return err
		}
		// Removed at once: the open file is the only way to it, and the
		// space comes back when it is closed or the process stops.
		_ = os.Remove(f.Name())
		l.f = f
	}
	err := l.writeFile(l.buf.Bytes())
	l.buf.Reset()
	return err
}

func (l *changeLog) writeFile(b []byte) error {
	n, err := l.f.Write(b)
	l.onDisk += int64(n)
	return err
}

// Value kinds in the log. A nil list (no old values for an insert) is
// told from an empty one by its count, stored plus one.
const (
	valNull byte = iota
	valInt
	valFloat
	valText
	valBlob
)

func appendValues(b []byte, vs []any) ([]byte, error) {
	if vs == nil {
		return append(b, 0), nil
	}
	b = binary.AppendUvarint(b, uint64(len(vs))+1)
	for _, v := range vs {
		switch x := v.(type) {
		case nil:
			b = append(b, valNull)
		case int64:
			b = binary.AppendVarint(append(b, valInt), x)
		case float64:
			b = binary.LittleEndian.AppendUint64(append(b, valFloat), math.Float64bits(x))
		case string:
			b = append(binary.AppendUvarint(append(b, valText), uint64(len(x))), x...)
		case []byte:
			b = append(binary.AppendUvarint(append(b, valBlob), uint64(len(x))), x...)
		default:
			return b, obs.E(obs.Internal, "a changed value of an unexpected kind", nil)
		}
	}
	return b, nil
}

// shapeChanged says statement stmt may have changed some table's columns,
// so each is read again the next time its rows change.
func (l *changeLog) shapeChanged(stmt int) { l.shapeAt = stmt }

// columns records the columns of tables changed by statement stmt, read
// now, after it ran. A table already known keeps its columns unless a
// shape may have changed since they were read.
func (l *changeLog) columns(ctx context.Context, conn *sql.Conn, tables []string, stmt int) error {
	for _, t := range tables {
		if have := l.cols[t]; len(have) > 0 && have[len(have)-1].from >= l.shapeAt {
			continue
		}
		cs, err := readColumns(ctx, conn, t)
		if err != nil {
			return err
		}
		c := columnsFrom{from: stmt, names: make([]string, len(cs))}
		var keyed []column
		for i, col := range cs {
			c.names[i] = col.name
			if col.pk > 0 {
				keyed = append(keyed, column{name: strconv.Itoa(i), pk: col.pk})
			}
		}
		sort.Slice(keyed, func(a, b int) bool { return keyed[a].pk < keyed[b].pk })
		for _, k := range keyed {
			p, _ := strconv.Atoi(k.name)
			c.keyCols = append(c.keyCols, p)
		}
		l.cols[t] = append(l.cols[t], c)
	}
	return nil
}

// Each calls fn with every change from the first, in order.
func (l *changeLog) Each(fn func(rowChange) error) error {
	if l == nil {
		return nil
	}
	return l.eachFrom(logMark{}, fn)
}

// errStop ends an Each early without an error.
var errStop = obs.E(obs.Internal, "stop reading changes", nil)

func (l *changeLog) eachFrom(m logMark, fn func(rowChange) error) error {
	if l.err != nil {
		return obs.E(obs.Internal, "write changed rows to disk", l.err)
	}
	// Read from m without reading what comes before it.
	var src io.Reader
	if m.size >= l.onDisk {
		src = bytes.NewReader(l.buf.Bytes()[m.size-l.onDisk:])
	} else {
		src = io.MultiReader(io.NewSectionReader(l.f, m.size, l.onDisk-m.size), bytes.NewReader(l.buf.Bytes()))
	}
	size := 64 << 10
	if l.n-m.n < 64 {
		size = 4 << 10 // a load reads back each row's change alone
	}
	r := bufio.NewReaderSize(src, size)
	for i := m.n; i < l.n; i++ {
		c, err := l.decode(r)
		if err != nil {
			return obs.E(obs.Internal, "read changed rows back", err)
		}
		if err := fn(c); err != nil {
			if err == errStop {
				return nil
			}
			return err
		}
	}
	return nil
}

func (l *changeLog) decode(r *bufio.Reader) (rowChange, error) {
	var c rowChange
	stmt, err := binary.ReadUvarint(r)
	if err != nil {
		return c, err
	}
	op, err := r.ReadByte()
	if err != nil {
		return c, err
	}
	t, err := binary.ReadUvarint(r)
	if err != nil || int(t) >= len(l.tables) {
		return c, orBad(err)
	}
	c.stmt, c.op, c.table = int(stmt), rowOp(op), l.tables[t]
	if c.rowid, err = binary.ReadVarint(r); err != nil {
		return c, err
	}
	if c.newRowID, err = binary.ReadVarint(r); err != nil {
		return c, err
	}
	if c.old, err = readValues(r); err != nil {
		return c, err
	}
	if c.new, err = readValues(r); err != nil {
		return c, err
	}
	n := max(len(c.old), len(c.new))
	cols := l.columnsAt(c.table, c.stmt)
	c.names, c.keyCols = cols.names, cols.keyCols
	if n != len(c.names) {
		names := make([]string, n)
		for i := range names {
			if i < len(cols.names) {
				names[i] = cols.names[i]
			} else {
				names[i] = "c" + strconv.Itoa(i)
			}
		}
		c.names = names
	}
	return c, nil
}

// columnsAt is the table's columns as they were after statement stmt.
func (l *changeLog) columnsAt(table string, stmt int) columnsFrom {
	list := l.cols[table]
	var out columnsFrom
	for _, c := range list {
		if c.from > stmt && out.names != nil {
			break
		}
		out = c
	}
	return out
}

func orBad(err error) error {
	if err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func readValues(r *bufio.Reader) ([]any, error) {
	n, err := binary.ReadUvarint(r)
	if err != nil || n == 0 {
		return nil, err
	}
	vs := make([]any, n-1)
	for i := range vs {
		k, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		switch k {
		case valNull:
		case valInt:
			x, err := binary.ReadVarint(r)
			if err != nil {
				return nil, err
			}
			vs[i] = x
		case valFloat:
			var b [8]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return nil, err
			}
			vs[i] = math.Float64frombits(binary.LittleEndian.Uint64(b[:]))
		case valText, valBlob:
			m, err := binary.ReadUvarint(r)
			if err != nil {
				return nil, err
			}
			b := make([]byte, m)
			if _, err := io.ReadFull(r, b); err != nil {
				return nil, err
			}
			if k == valText {
				vs[i] = string(b)
			} else {
				vs[i] = b
			}
		default:
			return nil, io.ErrUnexpectedEOF
		}
	}
	return vs, nil
}
