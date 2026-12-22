package sqlite

import (
	"errors"

	driver "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// IsTooBig reports whether err is SQLite refusing a string, blob or row
// longer than the connection's longest value (SQLITE_TOOBIG): for a bot's
// statement, limits.ValueBytes.
func IsTooBig(err error) bool {
	return primary(err) == sqlite3.SQLITE_TOOBIG
}

// IsNoMem reports whether err is SQLite failing to get memory
// (SQLITE_NOMEM): the process's heap limit was reached, or a statement's
// program grew past its most instructions.
func IsNoMem(err error) bool {
	return primary(err) == sqlite3.SQLITE_NOMEM
}

func primary(err error) int {
	var e *driver.Error
	if !errors.As(err, &e) {
		return -1
	}
	return e.Code() & 0xff
}
