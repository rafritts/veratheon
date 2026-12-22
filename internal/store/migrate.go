package store

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/migrations"
)

type migration struct {
	version int
	name    string
	sql     string
}

// all is read once: the files are part of the binary.
var all = mustLoad(migrations.FS)

// Latest is the schema version this binary brings a file to.
func Latest() int { return all[len(all)-1].version }

func mustLoad(files fs.FS) []migration {
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		panic(err)
	}
	var out []migration
	for _, name := range names {
		num, _, ok := strings.Cut(name, "_")
		v, err := strconv.Atoi(num)
		if !ok || err != nil || v <= 0 {
			panic(fmt.Sprintf("migration %s is not named NNNN_<concern>.sql", name))
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			panic(err)
		}
		out = append(out, migration{version: v, name: name, sql: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	// Numbers are reserved in ranges per concern, so there may be gaps; a
	// number used twice is a mistake.
	for i := 1; i < len(out); i++ {
		if out[i].version == out[i-1].version {
			panic(fmt.Sprintf("migrations %s and %s have the same number", out[i-1].name, out[i].name))
		}
	}
	if len(out) == 0 {
		panic("no migrations embedded")
	}
	return out
}

// Version reads the file's schema version: 0 for a file with none of
// Veratheon's tables yet.
func Version(ctx context.Context, conn *sql.Conn) (int, error) {
	var n int
	err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = 'v_meta'`).Scan(&n)
	if err != nil {
		return 0, obs.E(obs.Internal, "look for v_meta", err)
	}
	if n == 0 {
		return 0, nil
	}
	s, ok, err := MetaGet(ctx, conn, MetaSchemaVersion)
	if err != nil || !ok {
		return 0, err
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, obs.E(obs.WorkspaceDamaged, "schema version is not a number", err)
	}
	return v, nil
}

// Migrate brings the file to Latest, all or nothing, and reports the
// version it started from. A file newer than this binary is refused with
// obs.WorkspaceTooNew and left untouched.
func Migrate(ctx context.Context, conn *sql.Conn) (from int, err error) {
	from, err = Version(ctx, conn)
	if err != nil {
		return 0, err
	}
	if from > Latest() {
		return from, obs.Ef(obs.WorkspaceTooNew, nil, "file is at schema %d, this binary knows %d", from, Latest())
	}
	if from == Latest() {
		return from, nil
	}
	// A savepoint works both inside the checkout's transaction and alone.
	if _, err := conn.ExecContext(ctx, `SAVEPOINT migrate`); err != nil {
		return from, obs.E(obs.Internal, "begin migration", err)
	}
	if err := apply(ctx, conn, from); err != nil {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `ROLLBACK TO migrate`)
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `RELEASE migrate`)
		return from, err
	}
	if _, err := conn.ExecContext(ctx, `RELEASE migrate`); err != nil {
		return from, obs.E(obs.Internal, "finish migration", err)
	}
	return from, nil
}

// after is the work in Go a migration needs once its SQL has run, for
// what SQL alone cannot do: 0120 indexes the rows of the bot tables, which
// no migration can name; 0121 reads which stored references say a note is
// replaced.
var after = map[int]func(context.Context, *sql.Conn) error{
	120: RebuildSearch,
	121: FillRelations,
}

func apply(ctx context.Context, conn *sql.Conn, from int) error {
	var then []func(context.Context, *sql.Conn) error
	for _, m := range all {
		if m.version <= from {
			continue
		}
		if _, err := conn.ExecContext(ctx, m.sql); err != nil {
			return obs.Ef(obs.Internal, err, "apply migration %d", m.version)
		}
		if err := MetaSet(ctx, conn, MetaSchemaVersion, strconv.Itoa(m.version)); err != nil {
			return err
		}
		if fn, ok := after[m.version]; ok {
			then = append(then, fn)
		}
	}
	// The Go work runs once the schema is the latest, which is what it
	// is written against.
	for _, fn := range then {
		if err := fn(ctx, conn); err != nil {
			return err
		}
	}
	return nil
}

// Schema is checkout.Schema: Prepare and Behind.
type Schema struct{}

func (Schema) Prepare(ctx context.Context, conn *sql.Conn, existed bool) (bool, error) {
	return Prepare(ctx, conn, existed)
}

func (Schema) Behind(ctx context.Context, conn *sql.Conn) (bool, error) {
	v, err := Version(ctx, conn)
	return v < Latest(), err
}

// Prepare creates Veratheon's tables in a new file and seeds it, or
// upgrades an older file. upgraded is true when it changed a file that
// existed, which is when the file as it was is kept as a marked copy.
func Prepare(ctx context.Context, conn *sql.Conn, existed bool) (upgraded bool, err error) {
	from, err := Migrate(ctx, conn)
	if err != nil {
		return false, err
	}
	if from == 0 {
		return false, Seed(ctx, conn, time.Now())
	}
	return existed && from < Latest(), nil
}
