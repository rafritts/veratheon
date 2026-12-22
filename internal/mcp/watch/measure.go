package watch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// holding is what an area (or the whole workspace) holds: notes, docs and
// tables with their rows, so a place holding only tables or docs does not
// read as empty.
type holding struct {
	notes, noteBytes int64
	docs, docBytes   int64
	tables, rows     int64
	last             time.Time
	lastBy           string
}

// measure reads what is under folder ("" for everything) and, for an
// area, the tables whose prefix puts them in it.
func measure(ctx context.Context, tx *workspace.Tx, folder, area string) (holding, error) {
	var h holding
	for _, q := range []struct {
		from         string
		sizeCol      string
		count, bytes *int64
	}{
		{"v_notes", "length(CAST(body AS BLOB))", &h.notes, &h.noteBytes},
		{"v_docs", "size", &h.docs, &h.docBytes},
	} {
		var c cond
		c.add("removed = 0")
		c.prefix("path", folder)
		var last, by string
		if err := tx.Conn.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(`+q.sizeCol+`), 0), coalesce(max(updated_at), ''),
			coalesce((SELECT author FROM `+q.from+c.where()+` ORDER BY updated_at DESC, id DESC LIMIT 1), '') FROM `+q.from+c.where(),
			append(append([]any{}, c.args...), c.args...)...).Scan(q.count, q.bytes, &last, &by); err != nil {
			return h, obs.E(obs.Internal, "measure an area", err)
		}
		if last != "" {
			t, err := store.ParseTime(last)
			if err != nil {
				return h, err
			}
			if t.After(h.last) {
				h.last, h.lastBy = t, by
			}
		}
	}
	q, args := `SELECT name FROM v_tables`, []any{}
	if folder != "" {
		q, args = q+` WHERE area = ?`, []any{area}
	}
	names, err := strList(ctx, tx, q, args...)
	if err != nil {
		return h, err
	}
	for _, n := range names {
		var rows int64
		if err := tx.Conn.QueryRowContext(ctx, "SELECT count(*) FROM "+sqlquote.Ident(n)).Scan(&rows); err != nil {
			continue // registered but gone from the file: watch op=structure says so
		}
		h.tables++
		h.rows += rows
	}
	return h, nil
}

// words is every part, zeros included, for the workspace as a whole:
// "188 notes, 412,000 bytes · 2 tables, 1,815 rows · 3 docs, 4,100,000 bytes".
func (h holding) words() string {
	return fmt.Sprintf("%s, %s · %s, %s · %s, %s", count(h.notes, "note"), size(h.noteBytes),
		count(h.tables, "table"), count(h.rows, "row"), count(h.docs, "doc"), size(h.docBytes))
}

// brief is the parts an area has, so a line stays short: "2 tables, 1,815
// rows · 3 docs, 4,100,000 bytes", or "empty: no notes, tables or docs".
func (h holding) brief() string {
	var parts []string
	if h.notes > 0 {
		parts = append(parts, count(h.notes, "note")+", "+size(h.noteBytes))
	}
	if h.tables > 0 {
		parts = append(parts, count(h.tables, "table")+", "+count(h.rows, "row"))
	}
	if h.docs > 0 {
		parts = append(parts, count(h.docs, "doc")+", "+size(h.docBytes))
	}
	if len(parts) == 0 {
		return "empty: no notes, tables or docs"
	}
	return strings.Join(parts, " · ")
}
