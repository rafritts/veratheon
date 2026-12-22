package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// RebuildSearch indexes everything again from what the file holds: every
// item, by touching each one so its own trigger writes its entry, and the
// rows of every bot table. It runs after migration 0120 on every file
// (store.apply), and is what the index is checked against.
func RebuildSearch(ctx context.Context, conn *sql.Conn) error {
	for _, q := range []string{
		`DELETE FROM v_search_entries`,
		`INSERT INTO v_search (v_search) VALUES ('delete-all')`,
		`INSERT INTO v_search_names (v_search_names) VALUES ('delete-all')`,
		`UPDATE v_notes SET removed = removed`,
		`UPDATE v_docs SET removed = removed`,
		`UPDATE v_tables SET description = description`,
		`UPDATE v_pointers SET removed = removed`,
		`UPDATE v_principals SET name = name`,
		`UPDATE v_groups SET purpose = purpose`,
		`UPDATE v_comments SET body = body`,
		`UPDATE v_desk SET note = note`,
		`UPDATE v_issues SET title = title`,
		`UPDATE v_queue_items SET title = title`,
		`INSERT INTO v_search_rows (v_search_rows) VALUES ('delete-all')`,
		`DELETE FROM v_search_rowkeys`,
		`DELETE FROM v_search_tables`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return obs.E(obs.Internal, "rebuild search index", err)
		}
	}
	tables, err := BotTables(ctx, conn)
	if err != nil {
		return err
	}
	for _, t := range tables {
		if err := ReindexTable(ctx, conn, t); err != nil {
			return err
		}
	}
	return nil
}

// SearchIndexDiff compares the index as it is with the index rebuilt from
// the file, and says where they differ, or "" when they agree. It changes
// the file (it optimizes the index and makes temporary tables) and rolls
// the rebuild back: run it on a copy. Tests use it to catch a write that
// left the index behind.
func SearchIndexDiff(ctx context.Context, conn *sql.Conn) (string, error) {
	for _, q := range []string{
		`CREATE VIRTUAL TABLE IF NOT EXISTS temp.vs_i USING fts5vocab (main, v_search, instance)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS temp.vn_i USING fts5vocab (main, v_search_names, instance)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS temp.vr_i USING fts5vocab (main, v_search_rows, instance)`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return "", obs.E(obs.Internal, "open search vocabulary", err)
		}
	}
	live, err := searchDigest(ctx, conn)
	if err != nil {
		return "", err
	}
	if _, err := conn.ExecContext(ctx, `SAVEPOINT rebuild`); err != nil {
		return "", obs.E(obs.Internal, "begin rebuild", err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `ROLLBACK TO rebuild`)
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `RELEASE rebuild`)
	}()
	if err := RebuildSearch(ctx, conn); err != nil {
		return "", err
	}
	fresh, err := searchDigest(ctx, conn)
	if err != nil {
		return "", err
	}
	return lineDiff(live, fresh), nil
}

// searchDigest is every entry, every indexed word with where it is, and
// every indexed row, as sorted lines that do not depend on entry ids.
func searchDigest(ctx context.Context, conn *sql.Conn) ([]string, error) {
	for _, t := range []string{"v_search", "v_search_names", "v_search_rows"} {
		if _, err := conn.ExecContext(ctx, `INSERT INTO `+t+` (`+t+`) VALUES ('optimize')`); err != nil {
			return nil, obs.E(obs.Internal, "optimize search index", err)
		}
	}
	queries := []string{
		`SELECT 'entry ' || kind || ' ' || key || ' | ' || name || ' | ' || title || ' | ' || area || ' | ' || who || ' | ' || at ||
		        ' | ' || created || ' | ' || version || ' | ' || extra || ' | ' || scope || ' | ' || size || ' | ' || textlen
		 FROM v_search_entries`,
		`SELECT 'word ' || coalesce(e.kind || ' ' || e.key, 'orphan ' || i.doc) || ' ' || i.col || ' ' || i.offset || ' ' || i.term
		 FROM temp.vs_i i LEFT JOIN v_search_entries e ON e.id = i.doc`,
		`SELECT 'name ' || coalesce(e.kind || ' ' || e.key, 'orphan ' || i.doc) || ' ' || i.col || ' ' || i.offset || ' ' || i.term
		 FROM temp.vn_i i LEFT JOIN v_search_entries e ON e.id = i.doc`,
		`SELECT 'table ' || name || ' ' || rows || ' ' || state FROM v_search_tables`,
		`SELECT 'row ' || coalesce(t.name, 'orphan') || ' ' ||
		        CASE WHEN i.doc & ` + fmt.Sprint(mappedBit) + ` <> 0 THEN coalesce(k.row_key, 'unnamed') ELSE i.doc & ` + fmt.Sprint(mappedBit-1) + ` END ||
		        ' ' || i.offset || ' ' || i.term
		 FROM temp.vr_i i
		 LEFT JOIN v_search_tables t ON t.tno = i.doc >> 40
		 LEFT JOIN v_search_rowkeys k ON k.id = i.doc & ` + fmt.Sprint(mappedBit-1),
	}
	var out []string
	for _, q := range queries {
		rows, err := conn.QueryContext(ctx, q)
		if err != nil {
			return nil, obs.E(obs.Internal, "digest search index", err)
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				rows.Close()
				return nil, obs.E(obs.Internal, "digest search index", err)
			}
			out = append(out, s)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, obs.E(obs.Internal, "digest search index", err)
		}
	}
	sort.Strings(out)
	return out, nil
}

// lineDiff names up to ten lines found in only one of two sorted lists.
func lineDiff(live, fresh []string) string {
	var out []string
	i, j := 0, 0
	for (i < len(live) || j < len(fresh)) && len(out) < 10 {
		switch {
		case j == len(fresh) || (i < len(live) && live[i] < fresh[j]):
			out = append(out, "only in the index:   "+live[i])
			i++
		case i == len(live) || fresh[j] < live[i]:
			out = append(out, "only in the rebuild: "+fresh[j])
			j++
		default:
			i++
			j++
		}
	}
	return strings.Join(out, "\n")
}
