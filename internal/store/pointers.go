package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Pointer is one row of v_pointers: a thing that lives elsewhere.
type Pointer struct {
	ID          int64
	Name        string
	System      string
	Address     string
	Area        string
	Description string
	MadeBy      string
	MadeAt      time.Time
	Removed     bool
}

const pointerCols = `id, name, system, address, area, description, made_by, made_at, removed`

func scanPointer(row interface{ Scan(...any) error }) (Pointer, error) {
	var p Pointer
	var by sql.NullString
	var at string
	var removed int
	if err := row.Scan(&p.ID, &p.Name, &p.System, &p.Address, &p.Area, &p.Description, &by, &at, &removed); err != nil {
		return Pointer{}, err
	}
	p.MadeBy, p.Removed = by.String, removed == 1
	var err error
	p.MadeAt, err = ParseTime(at)
	return p, err
}

// PointerByName returns the live pointer of that name, ignoring case, or
// obs.NotFound.
func PointerByName(ctx context.Context, conn *sql.Conn, name string) (Pointer, error) {
	p, err := scanPointer(conn.QueryRowContext(ctx,
		`SELECT `+pointerCols+` FROM v_pointers WHERE name = ? AND removed = 0`, name))
	if err != nil {
		return Pointer{}, notFound(err, "read pointer")
	}
	return p, nil
}

// PointerByID returns a pointer, live or unpointed, or obs.NotFound.
func PointerByID(ctx context.Context, conn *sql.Conn, id int64) (Pointer, error) {
	p, err := scanPointer(conn.QueryRowContext(ctx, `SELECT `+pointerCols+` FROM v_pointers WHERE id = ?`, id))
	if err != nil {
		return Pointer{}, notFound(err, "read pointer")
	}
	return p, nil
}

// PointerNames returns the names of every live pointer, by name.
func PointerNames(ctx context.Context, conn *sql.Conn) ([]string, error) {
	rows, err := conn.QueryContext(ctx, `SELECT name FROM v_pointers WHERE removed = 0 ORDER BY name`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list pointers", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, obs.E(obs.Internal, "read pointer name", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list pointers", err)
	}
	return out, nil
}

// InsertPointer registers a pointer and returns its id. A live pointer of
// the same name is obs.Conflict.
func InsertPointer(ctx context.Context, conn *sql.Conn, p Pointer) (int64, error) {
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_pointers (name, system, address, area, description, made_by, made_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.Name, p.System, p.Address, p.Area, p.Description, nullString(p.MadeBy), FormatTime(p.MadeAt))
	if err != nil {
		if isUnique(err) {
			return 0, obs.E(obs.Conflict, "a pointer of that name exists", nil)
		}
		return 0, obs.E(obs.Internal, "insert pointer", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, obs.E(obs.Internal, "read new pointer id", err)
	}
	return id, nil
}

// RemovePointer unpoints a live pointer. Its row stays, so lineage that
// names it can still say what it was.
func RemovePointer(ctx context.Context, conn *sql.Conn, id int64) error {
	res, err := conn.ExecContext(ctx, `UPDATE v_pointers SET removed = 1 WHERE id = ? AND removed = 0`, id)
	if err != nil {
		return obs.E(obs.Internal, "unpoint pointer", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return obs.E(obs.NotFound, "no live pointer with that id", nil)
	}
	return nil
}

// RevivePointer brings back the most recently unpointed pointer of that
// name with the fields of p, so lineage that named it names it again. It
// reports false when no unpointed pointer has the name.
func RevivePointer(ctx context.Context, conn *sql.Conn, p Pointer) (bool, error) {
	res, err := conn.ExecContext(ctx,
		`UPDATE v_pointers SET removed = 0, system = ?, address = ?, area = ?, description = ?
		 WHERE id = (SELECT id FROM v_pointers WHERE name = ? AND removed = 1 ORDER BY id DESC LIMIT 1)`,
		p.System, p.Address, p.Area, p.Description, p.Name)
	if err != nil {
		return false, obs.E(obs.Internal, "bring back pointer", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
