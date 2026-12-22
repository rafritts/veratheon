package record

import (
	"context"
	"database/sql"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A table is rebuilt from a source (the live table, or a dropped table in
// a retained copy of the file): its CREATE statements under a new name,
// its rows copied, then row history taken back. The service runs these
// statements itself, as it does a restore; the caller is the librarian and
// its right to create the new name was checked first.

// tableSource is a table to rebuild from.
type tableSource interface {
	db() queryer
	name() string
}

type queryer interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

type liveSource struct {
	s     *session
	table string
}

func (l liveSource) db() queryer  { return l.s.tx.Conn }
func (l liveSource) name() string { return l.table }
func (l liveSource) live() bool   { return true }
func (d *dropped) db() queryer    { return d.copy }
func (d *dropped) name() string   { return d.table }
func (d *dropped) live() bool     { return false }

// schemaOf reads a table's CREATE statement and its indexes' from a source.
func schemaOf(ctx context.Context, q queryer, table string) (string, []string, error) {
	rows, err := q.QueryContext(ctx, `SELECT type, coalesce(sql, '') FROM sqlite_schema WHERE tbl_name = ? AND type IN ('table', 'index') ORDER BY type DESC, name`, table)
	if err != nil {
		return "", nil, obs.E(obs.Internal, "read a table's statements", err)
	}
	defer rows.Close()
	var create string
	var idx []string
	for rows.Next() {
		var typ, text string
		if err := rows.Scan(&typ, &text); err != nil {
			return "", nil, obs.E(obs.Internal, "read a table's statements", err)
		}
		switch {
		case typ == "table":
			create = text
		case text != "":
			idx = append(idx, text)
		}
	}
	return create, idx, rows.Err()
}

// buildCopy creates name from the source and takes back changes on it.
func (s *session) buildCopy(ctx context.Context, src tableSource, name string, changes []store.RowChange) (*execution, *answer.Refusal, error) {
	conn := s.tx.Conn
	create, idx, err := schemaOf(ctx, src.db(), src.name())
	if err != nil {
		return nil, nil, err
	}
	if create == "" {
		return nil, &answer.Refusal{Code: obs.NotFound, Why: "The table " + src.name() + " is not in the source. Nothing was changed."}, nil
	}
	before, err := readShapes(ctx, conn)
	if err != nil {
		return nil, nil, err
	}
	stmt, err := renamedCreate(create, name, "")
	if err != nil {
		return nil, nil, err
	}
	if _, err := conn.ExecContext(ctx, stmt); err != nil {
		return nil, nil, obs.E(obs.Internal, "create a recovered table", err)
	}
	for i, ix := range idx {
		ixName := name + "_ix" + itoaPlain(i+1)
		q, err := renamedCreate(ix, ixName, name)
		if err != nil {
			return nil, nil, err
		}
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return nil, nil, obs.E(obs.Internal, "index a recovered table", err)
		}
	}
	ex := &execution{reads: map[string]bool{}, writes: map[string]bool{name: true}}
	if ex.rows, err = s.copyRows(ctx, src, name, strings.Contains(strings.ToUpper(create), "WITHOUT ROWID")); err != nil {
		return nil, nil, err
	}
	steps, err := rewindSteps(name, changes)
	if err != nil {
		return nil, nil, err
	}
	for _, st := range steps {
		res, err := conn.ExecContext(ctx, st.q, st.args...)
		if err != nil {
			return nil, &answer.Refusal{Code: obs.Conflict, Why: "Row history does not take " + src.name() + " back cleanly (SQLite says " +
				sqliteMessage(err) + "): it was changed where history was not kept. Nothing was changed."}, nil
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, &answer.Refusal{Code: obs.Conflict, Why: "Row history does not take " + src.name() +
				" back cleanly: a recorded change finds no row. It was changed where history was not kept. Nothing was changed."}, nil
		}
	}
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM `+sqlquote.Name(name)).Scan(&ex.rows); err != nil {
		return nil, nil, obs.E(obs.Internal, "count a recovered table", err)
	}
	after, err := readShapes(ctx, conn)
	if err != nil {
		return nil, nil, err
	}
	for _, sh := range diffShapes(before, after, emptyEffects()) {
		ex.shapes = append(ex.shapes, sh)
	}
	return ex, nil, nil
}

// copyRows copies every row of the source into name, rowids included.
func (s *session) copyRows(ctx context.Context, src tableSource, name string, withoutRowid bool) (int64, error) {
	conn := s.tx.Conn
	cols, err := sourceColumns(ctx, src.db(), src.name())
	if err != nil {
		return 0, err
	}
	list := make([]string, len(cols))
	for i, c := range cols {
		list[i] = sqlquote.Name(c)
	}
	names := strings.Join(list, ", ")
	if !withoutRowid {
		names = "rowid, " + names
	}
	if l, ok := src.(interface{ live() bool }); ok && l.live() {
		res, err := conn.ExecContext(ctx, `INSERT INTO `+sqlquote.Name(name)+` (`+names+`) SELECT `+names+` FROM `+sqlquote.Name(src.name()))
		if err != nil {
			return 0, obs.E(obs.Internal, "copy rows into a recovered table", err)
		}
		n, _ := res.RowsAffected()
		return n, nil
	}
	rows, err := src.db().QueryContext(ctx, `SELECT `+names+` FROM `+sqlquote.Name(src.name()))
	if err != nil {
		return 0, obs.E(obs.Internal, "read a retained table", err)
	}
	defer rows.Close()
	width := len(cols)
	if !withoutRowid {
		width++
	}
	ins, err := conn.PrepareContext(ctx, `INSERT INTO `+sqlquote.Name(name)+` (`+names+`) VALUES (`+marks(width)+`)`)
	if err != nil {
		return 0, obs.E(obs.Internal, "prepare to copy rows", err)
	}
	defer ins.Close()
	vals := make([]any, width)
	ptrs := make([]any, width)
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	var n int64
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return 0, obs.E(obs.Internal, "read a retained row", err)
		}
		if _, err := ins.ExecContext(ctx, vals...); err != nil {
			return 0, obs.E(obs.Internal, "copy a retained row", err)
		}
		n++
	}
	return n, rows.Err()
}

func sourceColumns(ctx context.Context, q queryer, table string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT name FROM pragma_table_xinfo(?) WHERE hidden = 0 ORDER BY cid`, table)
	if err != nil {
		return nil, obs.E(obs.Internal, "read a source table's columns", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, obs.E(obs.Internal, "read a source table's columns", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
