package record

import (
	"database/sql"
	"strings"
	"sync"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/obs"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Row changes are seen through SQLite's pre-update hook, which the driver
// exposes (modernc.org/sqlite HookRegisterer). SQLite calls it once for
// every row a statement inserts, updates or deletes, with the old and new
// values, including rows deleted by a REPLACE conflict and by a cascading
// foreign key, and in WITHOUT ROWID tables. No trigger is added to any bot
// table.
//
// The hook runs inside sqlite3_step and must not use the connection, so it
// only writes the values to the call's changeLog (spool.go), which holds
// them on disk past a small size; they are turned into history rows once
// the statement has finished.

// maxCapturedBytes bounds the row values one call may carry (on disk, in
// its changeLog). A call changing more than this is refused: it would not
// fit in a call anyway.
const maxCapturedBytes = limits.ChangeCapturedBytes

// fileCapturedBytes is the same bound for the routes made for more than a
// call carries: a SQL file and a load.
const fileCapturedBytes = limits.FileCapturedBytes

type rowOp byte

const (
	opInsert rowOp = 'i'
	opUpdate rowOp = 'u'
	opDelete rowOp = 'd'
)

func (o rowOp) String() string {
	switch o {
	case opInsert:
		return "insert"
	case opUpdate:
		return "update"
	}
	return "delete"
}

// event is one changed row as the hook saw it.
type event struct {
	stmt     int // index of the statement, from 0
	op       rowOp
	table    string
	rowid    int64 // the old rowid, or the new one for an insert; meaningless WITHOUT ROWID
	newRowID int64 // the rowid after an insert or update
	old, new []any
}

// capture writes events to its log while it is on.
type capture struct {
	limit    int // most bytes of values carried; maxCapturedBytes unless raised
	mu       sync.Mutex
	on       bool
	stmt     int
	log      *changeLog
	touched  []string // tables changed since the last take
	bytes    int
	overflow bool
	err      error
}

func installCapture(conn *sql.Conn, log *changeLog) (*capture, error) {
	c := &capture{limit: maxCapturedBytes, log: log}
	err := conn.Raw(func(dc any) error {
		h, ok := dc.(sqlite.HookRegisterer)
		if !ok {
			return obs.E(obs.Internal, "driver has no pre-update hook", nil)
		}
		h.RegisterPreUpdateHook(c.hook)
		return nil
	})
	if err != nil {
		return nil, obs.E(obs.Internal, "install pre-update hook", err)
	}
	return c, nil
}

func removeCapture(conn *sql.Conn) {
	_ = conn.Raw(func(dc any) error {
		if h, ok := dc.(sqlite.HookRegisterer); ok {
			h.RegisterPreUpdateHook(nil)
		}
		return nil
	})
}

// start records the next statement's changes; stop ends that.
func (c *capture) start(stmt int) {
	c.mu.Lock()
	c.on, c.stmt = true, stmt
	c.mu.Unlock()
}

func (c *capture) stop() {
	c.mu.Lock()
	c.on = false
	c.mu.Unlock()
}

// take returns the tables changed since the last take, and whether the
// capture is still complete.
func (c *capture) take() ([]string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.touched
	c.touched = nil
	return out, !c.overflow, c.err
}

// drop forgets what the statement begun at m wrote: it failed.
func (c *capture) drop(m logMark) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.log.truncate(m)
	c.touched = nil
}

func (c *capture) hook(d sqlite.SQLitePreUpdateData) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.on || c.overflow || c.err != nil {
		return
	}
	name := strings.ToLower(d.TableName)
	if strings.HasPrefix(name, "v_") || strings.HasPrefix(name, "sqlite_") || d.DatabaseName != "main" {
		return
	}
	e := event{stmt: c.stmt, table: d.TableName, rowid: d.OldRowID, newRowID: d.NewRowID}
	n := d.Count()
	switch d.Op {
	case sqlite3.SQLITE_INSERT:
		e.op, e.rowid = opInsert, d.NewRowID
	case sqlite3.SQLITE_UPDATE:
		e.op = opUpdate
	default:
		e.op = opDelete
	}
	if e.op != opInsert {
		e.old = make([]any, n)
		if err := d.Old(e.old...); err != nil {
			c.err = err
			return
		}
	}
	if e.op != opDelete {
		e.new = make([]any, n)
		if err := d.New(e.new...); err != nil {
			c.err = err
			return
		}
	}
	c.bytes += valuesSize(e.old) + valuesSize(e.new) + 64
	if c.bytes > c.limit {
		c.overflow = true
		return
	}
	if err := c.log.write(e); err != nil {
		c.err = err
		return
	}
	for _, t := range c.touched {
		if t == e.table {
			return
		}
	}
	c.touched = append(c.touched, e.table)
}

func valuesSize(vs []any) int {
	n := 0
	for _, v := range vs {
		switch x := v.(type) {
		case string:
			n += len(x)
		case []byte:
			n += len(x)
		default:
			n += 8
		}
	}
	return n
}
