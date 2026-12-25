package record

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/sqlquote"
)

// Which foreign key a failed statement broke, and with what value. SQLite
// says only "FOREIGN KEY constraint failed"; a bot correcting its data
// needs the column, the value and the table it should have been found in,
// as the Rule refusal gives them.

// maxMissingShown bounds the distinct missing values named for one key.
const maxMissingShown = 10

// maxProbed bounds the broken references a probe reads back.
const maxProbed = 200

func isForeignKeyFailure(err error) bool {
	return err != nil && strings.Contains(err.Error(), "FOREIGN KEY constraint failed")
}

// missingParent is one reference with no row to point at.
type missingParent struct {
	child, parent string
	from          []string
	vals          []any // nil when the row could not be read back
}

func (m missingParent) columns() string {
	if len(m.from) == 1 {
		return m.from[0]
	}
	return "(" + strings.Join(m.from, ", ") + ")"
}

func (m missingParent) value() string {
	if m.vals == nil {
		return ""
	}
	parts := make([]string, len(m.vals))
	for i, v := range m.vals {
		parts[i] = literal(v, 40)
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

// String is "customer_id 402 has no row in crm_customers".
func (m missingParent) String() string {
	if v := m.value(); v != "" {
		return m.columns() + " " + v + " has no row in " + m.parent
	}
	return m.columns() + " points at no row in " + m.parent
}

// missingSet gathers the distinct missing values of each key, bounded.
type missingSet struct {
	order []string
	keys  map[string]*missingKey
}

type missingKey struct {
	first    missingParent
	seen     map[string]bool
	shown    []string
	distinct int
}

func (s *missingSet) add(m missingParent) {
	if s.keys == nil {
		s.keys = map[string]*missingKey{}
	}
	k := m.child + "\x00" + m.columns() + "\x00" + m.parent
	mk, ok := s.keys[k]
	if !ok {
		mk = &missingKey{first: m, seen: map[string]bool{}}
		s.keys[k] = mk
		s.order = append(s.order, k)
	}
	v := m.value()
	if v == "" || mk.seen[v] {
		return
	}
	mk.distinct++
	if len(mk.seen) < 1000 {
		mk.seen[v] = true
	}
	if len(mk.shown) < maxMissingShown {
		mk.shown = append(mk.shown, v)
	}
}

func (s *missingSet) empty() bool { return len(s.order) == 0 }

// lines are one line per key: "crm_tickets.customer_id with no row in
// crm_customers: 402, 405 (2 distinct values)".
func (s *missingSet) lines() []string {
	var out []string
	for _, k := range s.order {
		mk := s.keys[k]
		line := fmt.Sprintf("%s.%s values with no row in %s", mk.first.child, mk.first.columns(), mk.first.parent)
		if len(mk.shown) == 0 {
			out = append(out, line)
			continue
		}
		line += ": " + strings.Join(mk.shown, ", ")
		switch {
		case mk.distinct > len(mk.shown):
			line += fmt.Sprintf(" (%s distinct; the first %d shown)", count(int64(mk.distinct)), len(mk.shown))
		default:
			line += fmt.Sprintf(" (%s)", plural(mk.distinct, "distinct value"))
		}
		out = append(out, line)
	}
	return out
}

// parentKeyColumns are the columns of the parent a key points at: those
// it names, or the parent's primary key.
func parentKeyColumns(ctx context.Context, conn *sql.Conn, k foreignKey) ([]string, error) {
	if len(k.to) > 0 && k.to[0] != "" {
		return k.to, nil
	}
	cols, err := readColumns(ctx, conn, k.table)
	if err != nil {
		return nil, err
	}
	pk := make([]string, 0, len(k.from))
	for want := 1; want <= len(cols); want++ {
		for _, c := range cols {
			if c.pk == want {
				pk = append(pk, c.name)
			}
		}
	}
	return pk, nil
}

// missingParents checks the values a row is about to carry against each
// foreign key of its table, as SQLite does: a key with a NULL in it, or a
// column the row leaves to its default, is not checked here. It must not
// run while the guard is in force.
func missingParents(ctx context.Context, conn *sql.Conn, table string, keys []foreignKey, byCol map[string]any) ([]missingParent, error) {
	var out []missingParent
next:
	for _, k := range keys {
		if isReservedTableName(k.table) {
			continue
		}
		vals := make([]any, len(k.from))
		for i, c := range k.from {
			v, ok := byCol[strings.ToLower(c)]
			if !ok || v == nil {
				continue next
			}
			vals[i] = v
		}
		to, err := parentKeyColumns(ctx, conn, k)
		if err != nil {
			return nil, err
		}
		if len(to) != len(k.from) {
			continue
		}
		conds := make([]string, len(to))
		for i, c := range to {
			conds[i] = sqlquote.Name(c) + " = ?"
		}
		var one int
		err = conn.QueryRowContext(ctx, `SELECT 1 FROM `+sqlquote.Name(k.table)+` WHERE `+strings.Join(conds, " AND ")+` LIMIT 1`, vals...).Scan(&one)
		switch {
		case err == sql.ErrNoRows:
			out = append(out, missingParent{child: table, parent: k.table, from: k.from, vals: vals})
		case err != nil:
			return nil, obs.E(obs.Internal, "check a foreign key value", err)
		}
	}
	return out, nil
}

// violation is one row of PRAGMA foreign_key_check.
type violation struct {
	table, parent string
	rowid         sql.NullInt64
	fkid          int
}

func (v violation) key() string {
	return fmt.Sprintf("%s\x00%d\x00%v\x00%d", v.table, v.rowid.Int64, v.rowid.Valid, v.fkid)
}

func fkViolations(ctx context.Context, conn *sql.Conn) ([]violation, error) {
	rows, err := conn.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return nil, obs.E(obs.Internal, "check foreign keys", err)
	}
	defer rows.Close()
	var out []violation
	for rows.Next() {
		var v violation
		if err := rows.Scan(&v.table, &v.rowid, &v.parent, &v.fkid); err != nil {
			return nil, obs.E(obs.Internal, "check foreign keys", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "check foreign keys", err)
	}
	return out, nil
}

// probeForeignKeys finds what a statement that failed on a foreign key
// would have broken: it runs the statement again under the guard with
// foreign keys deferred, inside a savepoint it always rolls back, and
// reads the references left with no row to point at. References already
// broken before the statement are not its doing and are left out.
func probeForeignKeys(ctx context.Context, conn *sql.Conn, g *guarded, q string, args []any) (*missingSet, error) {
	before, err := fkViolations(ctx, conn)
	if err != nil {
		return nil, err
	}
	old := map[string]bool{}
	for _, v := range before {
		old[v.key()] = true
	}
	if _, err := conn.ExecContext(ctx, `SAVEPOINT fk_probe`); err != nil {
		return nil, obs.E(obs.Internal, "begin foreign key probe", err)
	}
	defer func() {
		bg := context.WithoutCancel(ctx)
		_, _ = conn.ExecContext(bg, `ROLLBACK TO fk_probe`)
		_, _ = conn.ExecContext(bg, `RELEASE fk_probe`)
		_, _ = conn.ExecContext(bg, `PRAGMA defer_foreign_keys = OFF`)
	}()
	if _, err := conn.ExecContext(ctx, `PRAGMA defer_foreign_keys = ON`); err != nil {
		return nil, obs.E(obs.Internal, "defer foreign keys", err)
	}
	set := &missingSet{}
	if r := g.exec(ctx, q, args); r.err != nil || r.denial != nil {
		return set, nil
	}
	after, err := fkViolations(ctx, conn)
	if err != nil {
		return nil, err
	}
	keys := map[string][]foreignKey{}
	read := 0
	for _, v := range after {
		if old[v.key()] || read == maxProbed {
			continue
		}
		read++
		ks, ok := keys[v.table]
		if !ok {
			if ks, err = readForeignKeys(ctx, conn, v.table); err != nil {
				return nil, err
			}
			keys[v.table] = ks
		}
		for _, k := range ks {
			if k.id != v.fkid {
				continue
			}
			m := missingParent{child: v.table, parent: v.parent, from: k.from}
			if v.rowid.Valid {
				cols := make([]string, len(k.from))
				for i, c := range k.from {
					cols[i] = sqlquote.Name(c)
				}
				vals := make([]any, len(k.from))
				ptrs := make([]any, len(vals))
				for i := range vals {
					ptrs[i] = &vals[i]
				}
				if err := conn.QueryRowContext(ctx, `SELECT `+strings.Join(cols, ", ")+` FROM `+sqlquote.Name(v.table)+` WHERE rowid = ?`, v.rowid.Int64).Scan(ptrs...); err == nil {
					m.vals = vals
				}
			}
			set.add(m)
		}
	}
	return set, nil
}
