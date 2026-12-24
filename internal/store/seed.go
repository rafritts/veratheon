package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

// Built-in names a new file is seeded with.
const (
	AreaGeneral = "general"
	AreaIssues  = "issues"
	AreaQueues  = "queues"
	FolderIssue = "issues/"
	FolderQueue = "queues/"
)

// BuiltinArea says whether an area is one every file is seeded with, which
// cannot be archived, renamed or removed.
func BuiltinArea(name string) bool {
	switch name {
	case AreaGeneral, AreaIssues, AreaQueues:
		return true
	}
	return false
}

// WorkArea says whether an area holds issues or queues rather than notes:
// it is not offered as a place to put things.
func WorkArea(name string) bool { return name == AreaIssues || name == AreaQueues }

// Seed fills a new file with its built-in principals (tyrant and human)
// and built-in areas (general, issues, queues).
func Seed(ctx context.Context, conn *sql.Conn, now time.Time) error {
	at := FormatTime(now)
	stmts := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO v_principals (id, name, kind, created_at) VALUES (?, ?, ?, ?)`,
			[]any{TyrantID, TyrantName, string(KindAgent), at}},
		{`INSERT INTO v_principals (id, name, kind, created_at) VALUES (?, ?, ?, ?)`,
			[]any{HumanID, HumanName, string(KindHuman), at}},
		{`INSERT INTO v_areas (name, purpose, folder, table_prefix, created_at) VALUES (?, ?, ?, ?, ?)`,
			[]any{AreaGeneral, "General workspace notes, docs, and tables.", "general/", "general_", at}},
		{`INSERT INTO v_areas (name, purpose, folder, table_prefix, created_at) VALUES (?, ?, ?, NULL, ?)`,
			[]any{AreaIssues, "Tracked issues: tickets opened, worked, and closed, #issues/<n>.", FolderIssue, at}},
		{`INSERT INTO v_areas (name, purpose, folder, table_prefix, created_at) VALUES (?, ?, ?, NULL, ?)`,
			[]any{AreaQueues, "Work queues: leased items added, taken, finished, and passed on.", FolderQueue, at}},
	}
	for _, s := range stmts {
		if _, err := conn.ExecContext(ctx, s.sql, s.args...); err != nil {
			return obs.E(obs.Internal, "seed a new workspace file", err)
		}
	}
	return nil
}
