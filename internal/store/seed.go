package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Built-in names a new file is seeded with.
const (
	GroupEveryone = "everyone"
	AreaGeneral   = "general"
	AreaHome      = "home"
	AreaGuests    = "guests"
	// AreaIssues holds the team's issues and AreaQueues its work queues;
	// neither holds notes, docs or tables (VERATHEON_APP.md, "Issues" and
	// "Queues").
	AreaIssues  = "issues"
	AreaQueues  = "queues"
	FolderIssue = "issues/"
	FolderQueue = "queues/"
)

// BuiltinArea says whether an area is one every file is seeded with, which
// cannot be archived, renamed or removed.
func BuiltinArea(name string) bool {
	switch name {
	case AreaGeneral, AreaHome, AreaGuests, AreaIssues, AreaQueues:
		return true
	}
	return false
}

// WorkArea says whether an area holds issues or queues rather than notes:
// it is not offered as a place to put things.
func WorkArea(name string) bool { return name == AreaIssues || name == AreaQueues }

// Seed fills a new file as VERATHEON_APP.md section 9 says: the everyone
// group, the general area and its folder with write on it to everyone, and
// the home and guests areas, the issues area with write on it to everyone,
// and the queues area. Custody of every built-in folder starts with no
// named custodian, which means the librarian, or the Chief of Staff while
// there is none.
func Seed(ctx context.Context, conn *sql.Conn, now time.Time) error {
	at := FormatTime(now)
	stmts := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO v_groups (name, purpose, builtin, created_at) VALUES (?, ?, 1, ?)`,
			[]any{GroupEveryone, "Every bot on the team. Guests are not in it.", at}},
		{`INSERT INTO v_areas (name, purpose, folder, table_prefix, created_at) VALUES (?, ?, ?, ?, ?)`,
			[]any{AreaGeneral, "Shared work, before the librarian has organised anything.", "general/", "general_", at}},
		{`INSERT INTO v_areas (name, purpose, folder, table_prefix, created_at) VALUES (?, ?, ?, NULL, ?)`,
			[]any{AreaHome, "Each team bot's own folder, home/<name>/.", "home/", at}},
		{`INSERT INTO v_areas (name, purpose, folder, table_prefix, created_at) VALUES (?, ?, ?, ?, ?)`,
			[]any{AreaGuests, "Each guest's own folder, guests/<name>/, and its tables guest_<name>_….", "guests/", "guest_", at}},
		{`INSERT INTO v_grants (group_name, level, on_kind, target, made_at) VALUES (?, 'write', 'area', ?, ?)`,
			[]any{GroupEveryone, AreaGeneral, at}},
		{`INSERT INTO v_areas (name, purpose, folder, table_prefix, created_at) VALUES (?, ?, ?, NULL, ?)`,
			[]any{AreaIssues, "The team's issues: tickets any bot opens, assigns and closes, #issues/<n>.", FolderIssue, at}},
		{`INSERT INTO v_areas (name, purpose, folder, table_prefix, created_at) VALUES (?, ?, ?, NULL, ?)`,
			[]any{AreaQueues, "Work queues: items bots add, take, finish and pass on.", FolderQueue, at}},
		{`INSERT INTO v_grants (group_name, level, on_kind, target, made_at) VALUES (?, 'write', 'area', ?, ?)`,
			[]any{GroupEveryone, AreaIssues, at}},
		{`INSERT INTO v_custody (kind, target, custodian, since) VALUES ('folder', 'general/', NULL, ?), ('folder', 'home/', NULL, ?), ('folder', 'guests/', NULL, ?),
			('folder', 'issues/', NULL, ?), ('folder', 'queues/', NULL, ?)`,
			[]any{at, at, at, at, at}},
	}
	for _, s := range stmts {
		if _, err := conn.ExecContext(ctx, s.sql, s.args...); err != nil {
			return obs.E(obs.Internal, "seed a new workspace file", err)
		}
	}
	return nil
}
