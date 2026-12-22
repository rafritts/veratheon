package look

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// thing is one note or doc a folder view counts and lists, by path.
type thing struct {
	kind    string // note or doc
	path    string
	version int
	author  string
	updated time.Time
	facts   string // the line a folder view shows for it alone
}

// tableThing is one table an area's view lists, written #name.
type tableThing struct {
	name    string
	rows    int
	changed time.Time
}

// contents is what the caller may read under a folder: its notes and docs,
// and, for an area, the area's tables; hidden counts what it may not.
type contents struct {
	things []thing
	notes  int
	docs   int
	tables []tableThing
	hidden int // notes, docs and tables together
	// hiddenNotes, hiddenDocs and hiddenTables say what hidden is made of.
	hiddenNotes, hiddenDocs, hiddenTables int
}

// hiddenWords is "1 note", "2 notes, 1 table": what the caller may not read.
func (c contents) hiddenWords() string {
	var parts []string
	for _, p := range []struct {
		n    int
		word string
	}{{c.hiddenNotes, "note"}, {c.hiddenDocs, "doc"}, {c.hiddenTables, "table"}} {
		if p.n > 0 {
			parts = append(parts, answer.Count(p.n, p.word))
		}
	}
	return strings.Join(parts, ", ")
}

func (c contents) words() string {
	parts := []string{answer.Count(c.notes, "note")}
	if c.docs > 0 {
		parts = append(parts, answer.Count(c.docs, "doc"))
	}
	if len(c.tables) > 0 {
		parts = append(parts, answer.Count(len(c.tables), "table"))
	}
	return strings.Join(parts, ", ")
}

// A table is the area's when its record says so or, without a record, when
// its name has the area's prefix.
func (v *viewer) contents(ctx context.Context, folder string, area *store.Area) (contents, error) {
	var c contents
	seen, hidden, err := v.under(folder)
	if err != nil {
		return c, err
	}
	c.hidden, c.hiddenNotes = hidden, hidden
	for _, n := range seen {
		c.things = append(c.things, thing{kind: "note", path: n.Path, version: n.Version, author: n.Author, updated: n.UpdatedAt, facts: v.noteFacts(n)})
	}
	c.notes = len(seen)
	for _, d := range v.docs {
		if !strings.HasPrefix(d.Path, folder) {
			continue
		}
		ok, err := v.gate.Readable(d.Path)
		if err != nil {
			return c, err
		}
		if !ok {
			c.hidden++
			c.hiddenDocs++
			continue
		}
		c.docs++
		c.things = append(c.things, thing{kind: "doc", path: d.Path, version: d.Version, author: d.Author, updated: d.UpdatedAt, facts: v.docFacts(d)})
	}
	if area == nil {
		return c, nil
	}
	tables, err := store.BotTables(ctx, v.tx.Conn)
	if err != nil {
		return c, err
	}
	for _, t := range tables {
		rec, found, err := store.TableRecordByName(ctx, v.tx.Conn, t)
		if err != nil {
			return c, err
		}
		if found && rec.Area != area.Name || !found && (area.TablePrefix == "" || !strings.HasPrefix(t, area.TablePrefix)) {
			continue
		}
		if !v.tx.May(grants.Read, grants.Table(t)) {
			c.hidden++
			c.hiddenTables++
			continue
		}
		tt := tableThing{name: t, changed: rec.CreatedAt}
		var last string
		if err := v.tx.Conn.QueryRowContext(ctx, `SELECT count(*) FROM `+sqlquote.Ident(t)).Scan(&tt.rows); err != nil {
			return c, obs.E(obs.Internal, "count table rows", err)
		}
		if err := v.tx.Conn.QueryRowContext(ctx,
			`SELECT coalesce(max(at), '') FROM (SELECT max(at) AS at FROM v_row_changes WHERE tbl = ? UNION ALL SELECT max(at) FROM v_schema_changes WHERE tbl = ?)`,
			t, t).Scan(&last); err != nil {
			return c, obs.E(obs.Internal, "read a table's last change", err)
		}
		if last != "" {
			if at, err := store.ParseTime(last); err == nil {
				tt.changed = at
			}
		}
		c.tables = append(c.tables, tt)
	}
	return c, nil
}

func (v *viewer) docFacts(d store.Doc) string {
	s := fmt.Sprintf("doc · v%d · %s, %s · changed by %s %s", d.Version, d.Type, answer.Size(int(d.Size)), v.people.Who(v.tx, d.Author), answer.Ago(v.tx.Now, d.UpdatedAt))
	if d.Description != "" {
		s += " · " + fmt.Sprintf("%q", answer.Clip(d.Description, 50))
	}
	return s
}

func (v *viewer) tableFacts(t tableThing) string {
	return fmt.Sprintf("table · %s · changed %s", answer.Count(t.rows, "row"), answer.Ago(v.tx.Now, t.changed))
}
