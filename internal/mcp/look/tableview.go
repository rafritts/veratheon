package look

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// maxColumns is how many columns a table's view names.
const maxColumns = 8

// table is look at=#table: its facts and its first rows. The record verb
// reads and profiles it; the next calls are those.
func (v *viewer) table(ctx context.Context, table string) (answer.Answer, error) {
	tx := v.tx
	if refusal, err := grantcheck.Allow(ctx, tx, v.people, grants.Read, grants.Table(table)); err != nil || refusal != nil {
		return answer.Answer{Refusal: refusal}, err
	}
	cols, err := columns(ctx, v, table)
	if err != nil {
		return answer.Answer{}, err
	}
	var rows int
	if err := tx.Conn.QueryRowContext(ctx, `SELECT count(*) FROM `+sqlquote.Ident(table)).Scan(&rows); err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "count table rows", err)
	}
	rec, _, err := store.TableRecordByName(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "look: #%s  (table)\n  %s · %s", table, answer.Count(rows, "row"), answer.Count(len(cols), "column"))
	shown := cols
	if len(shown) > maxColumns {
		shown = shown[:maxColumns]
	}
	b.WriteString(": " + strings.Join(shown, ", "))
	if len(cols) > maxColumns {
		fmt.Fprintf(&b, ", %d more", len(cols)-maxColumns)
	}
	keys, err := foreignKeys(ctx, v, table)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(keys) > 0 {
		b.WriteString("\n  foreign keys: " + strings.Join(keys, "; "))
	}
	if rec.Description != "" {
		fmt.Fprintf(&b, "\n  description: %q", answer.Clip(rec.Description, 200))
	} else {
		fmt.Fprintf(&b, "\n  description: none · record op=describe table=%s description=\"…\"", table)
	}
	if rec.CreatedBy != "" {
		fmt.Fprintf(&b, "\n  made by %s %s", v.people.Who(tx, rec.CreatedBy), answer.Ago(tx.Now, rec.CreatedAt))
	}
	by, err := v.tableReferrers(ctx, table)
	if err != nil {
		return answer.Answer{}, err
	}
	b.WriteString("\n  what refers to it: " + by)
	if hs, err := v.tableHandles(ctx, table); err != nil {
		return answer.Answer{}, err
	} else if hs != "" {
		b.WriteString("\n  handles: " + hs)
	}
	src, err := v.lineage(ctx, itemRef{kind: "table", path: table, name: table})
	if err != nil {
		return answer.Answer{}, err
	}
	b.WriteString("\n  sources: " + src)
	peek, err := v.tableRows(ctx, table)
	if err != nil {
		return answer.Answer{}, err
	}
	b.WriteString(peek)
	next := []answer.Call{answer.C("record", "describe", "table", table), answer.C("record", "sql", "sql", refs.TableSelect(table))}
	open, err := store.OpenThreadsOnTable(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	if open > 0 {
		fmt.Fprintf(&b, "\n  comments: %d open · comment op=list on=#%s", open, table)
		next = append(next, answer.C("comment", "list", "on", "#"+table))
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	pl, err := locate.Table(ctx, tx, v.people, table)
	if err != nil {
		return answer.Answer{}, err
	}
	next = append(next, answer.C("record", "status", "table", table))
	if !strings.HasPrefix(src, "none") {
		next = append(next, answer.C("source", "trace", "item", "#"+table))
	}
	return answer.Answer{Body: b.String(), Where: pl.String(), Next: next}, nil
}

// row is look at=#table/key: the row's columns, read now.
func (v *viewer) row(ctx context.Context, table, id string) (answer.Answer, error) {
	tx := v.tx
	if refusal, err := grantcheck.Allow(ctx, tx, v.people, grants.Read, grants.Table(table)); err != nil || refusal != nil {
		return answer.Answer{Refusal: refusal}, err
	}
	key, err := refs.RowKey(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	text, found, err := comment.ReadRow(ctx, tx, table, id)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "look: #%s/%s  (row of table %s, identified by %s)", table, id, table, key)
	if found {
		b.WriteString("\n  " + answer.Clip(text, 600))
	} else {
		fmt.Fprintf(&b, "\n  no row of %s has %s %s now", table, key, id)
	}
	refs2, err := store.ReferrersOfKey(ctx, tx.Conn, "row", table+"/"+id)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(refs2) > 0 {
		named, err := v.namedReferrers(refs2)
		if err != nil {
			return answer.Answer{}, err
		}
		b.WriteString("\n  what refers to it: " + named)
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	pl, err := locate.Table(ctx, tx, v.people, table)
	if err != nil {
		return answer.Answer{}, err
	}
	return answer.Answer{Body: b.String(), Where: pl.String(), Next: []answer.Call{
		answer.C("record", "sql", "sql", refs.RowSelect(table, key, id)),
		answer.C("look", "", "at", "#"+table),
	}}, nil
}

// columns names each column with its type, the key marked.
func columns(ctx context.Context, v *viewer, table string) ([]string, error) {
	rows, err := v.tx.Conn.QueryContext(ctx, `SELECT name, type, pk FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		return nil, obs.E(obs.Internal, "read table columns", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name, typ string
		var pk int
		if err := rows.Scan(&name, &typ, &pk); err != nil {
			return nil, obs.E(obs.Internal, "read table column", err)
		}
		s := name
		if typ != "" {
			s += " " + strings.ToLower(typ)
		}
		if pk > 0 {
			s += " (key)"
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// foreignKeys are a table's REFERENCES, one entry per key: "account_id
// references fin_accounts(id)".
func foreignKeys(ctx context.Context, v *viewer, table string) ([]string, error) {
	rows, err := v.tx.Conn.QueryContext(ctx,
		`SELECT id, "table", "from", coalesce("to", '') FROM pragma_foreign_key_list(?) ORDER BY id DESC, seq`, table)
	if err != nil {
		return nil, obs.E(obs.Internal, "read foreign keys", err)
	}
	defer rows.Close()
	type key struct {
		table    string
		from, to []string
	}
	var ks []key
	last := -1
	for rows.Next() {
		var id int
		var tbl, from, to string
		if err := rows.Scan(&id, &tbl, &from, &to); err != nil {
			return nil, obs.E(obs.Internal, "read foreign key", err)
		}
		if id != last {
			ks = append(ks, key{table: tbl})
			last = id
		}
		ks[len(ks)-1].from = append(ks[len(ks)-1].from, from)
		ks[len(ks)-1].to = append(ks[len(ks)-1].to, to)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "read foreign keys", err)
	}
	out := make([]string, len(ks))
	for i, k := range ks {
		from := strings.Join(k.from, ", ")
		if len(k.from) > 1 {
			from = "(" + from + ")"
		}
		out[i] = from + " references " + k.table
		if k.to[0] != "" {
			out[i] += "(" + strings.Join(k.to, ", ") + ")"
		}
	}
	return out, nil
}

// tableReferrers is the "what refers to it" line of a table: the live
// notes that refer to it or to one of its rows.
func (v *viewer) tableReferrers(ctx context.Context, table string) (string, error) {
	list, err := store.ReferrersOfTable(ctx, v.tx.Conn, table)
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "no note", nil
	}
	var shown []string
	hidden := 0
	for _, r := range list {
		ok, err := v.gate.Readable(r.Path)
		if err != nil {
			return "", err
		}
		switch {
		case !ok:
			hidden++
		case len(shown) < maxReferrers:
			shown = append(shown, r.Path)
		}
	}
	parts := shown
	if more := len(list) - hidden - len(shown); more > 0 {
		parts = append(parts, strconv.Itoa(more)+" more")
	}
	if hidden > 0 {
		parts = append(parts, strconv.Itoa(hidden)+" you hold no Grant to read")
	}
	return answer.Count(len(list), "note") + " (" + strings.Join(parts, ", ") + ")", nil
}

// tableHandles is the handles line of a table: its handles and its rows'.
func (v *viewer) tableHandles(ctx context.Context, table string) (string, error) {
	hs, err := store.HandlesOn(ctx, v.tx.Conn, "table", table)
	if err != nil || len(hs) == 0 {
		return "", err
	}
	var parts []string
	for i, h := range hs {
		if i == maxReferrers {
			parts = append(parts, strconv.Itoa(len(hs)-maxReferrers)+" more")
			break
		}
		what := ""
		if h.Kind == "row" {
			what = "row " + h.RowID + ", "
		}
		parts = append(parts, "#"+h.Name+" ("+what+"by "+v.people.Who(v.tx, h.MadeBy)+")")
	}
	return strings.Join(parts, " · "), nil
}
