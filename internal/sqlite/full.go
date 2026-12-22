package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	driver "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// IsFull reports whether err, anywhere in its chain, is SQLite refusing to
// grow the file past its maximum page count (SQLITE_FULL). It is how the
// plan's file size cap shows itself.
func IsFull(err error) bool {
	var e *driver.Error
	return errors.As(err, &e) && e.Code()&0xff == sqlite3.SQLITE_FULL
}

// unlimitedPages is SQLite's own ceiling for max_page_count.
const unlimitedPages = 4294967294

// Size is how big a connection's file is and may grow: bytes in use and
// the cap in bytes, from page_count, max_page_count and page_size.
func Size(ctx context.Context, conn *sql.Conn) (used, limit int64, err error) {
	var pages, maxPages, pageSize int64
	for _, q := range []struct {
		sql string
		out *int64
	}{{"PRAGMA page_count", &pages}, {"PRAGMA max_page_count", &maxPages}, {"PRAGMA page_size", &pageSize}} {
		if err := conn.QueryRowContext(ctx, q.sql).Scan(q.out); err != nil {
			return 0, 0, err
		}
	}
	return pages * pageSize, maxPages * pageSize, nil
}

// SetMaxBytes caps how large the file may grow on this connection, rounded
// down to whole pages; 0 or less lifts the cap. SQLite never sets the cap
// below the pages already in use, so a file already over it can still be
// written as long as it does not grow.
func SetMaxBytes(ctx context.Context, conn *sql.Conn, maxBytes int64) error {
	var pageSize int64
	if err := conn.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil {
		return err
	}
	pages := int64(unlimitedPages)
	if maxBytes > 0 {
		pages = max(maxBytes/pageSize, 1)
	}
	var got int64
	return conn.QueryRowContext(ctx, "PRAGMA max_page_count = "+strconv.FormatInt(pages, 10)).Scan(&got)
}
