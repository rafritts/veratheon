package record

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlguard"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
)

// SQLite's catalogue (sqlite_master, sqlite_schema) names every table in
// the file: Veratheon's own and those of areas the caller holds nothing
// on, with their CREATE statements. A bot reading it is shown the
// catalogue it may see instead: in a select, each name of the catalogue is
// replaced by a list of the catalogue's rows for the tables the caller may
// read, so the statement runs as written over those rows. The guard closes
// the real catalogue for every select, so a spelling not replaced here is
// refused, not served; and a statement that is not a select (CREATE TABLE
// … AS, INSERT … SELECT) may not name it at all.

// catalogueNote heads a result that read the catalogue.
const catalogueNote = "The catalogue here shows only the tables you may read, never Veratheon's own; record op=tables lists them with their rows and areas."

var catalogueNames = map[string]bool{"sqlite_master": true, "sqlite_schema": true, "sqlite_temp_master": true, "sqlite_temp_schema": true}

func namesCatalogue(t token) bool {
	switch t.kind {
	case tkWord, tkQuoted:
		return catalogueNames[strings.ToLower(unquote(t.text))]
	case tkString:
		return catalogueNames[strings.ToLower(unquoteString(t.text))]
	}
	return false
}

func unquoteString(s string) string {
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}

// followsTable are the words that may come straight after a table in a
// FROM, so that a word not among them is the table's alias.
var followsTable = map[string]bool{
	"WHERE": true, "JOIN": true, "LEFT": true, "RIGHT": true, "FULL": true, "INNER": true, "CROSS": true, "NATURAL": true,
	"ON": true, "USING": true, "GROUP": true, "ORDER": true, "LIMIT": true, "UNION": true, "EXCEPT": true, "INTERSECT": true,
	"WINDOW": true, "HAVING": true, "INDEXED": true, "NOT": true, "RETURNING": true, "OUTER": true,
}

// catalogueSource is the catalogue the caller may see, as a subquery with
// the catalogue's columns.
func (s *session) catalogueSource(ctx context.Context, conn *sql.Conn) (string, error) {
	rows, err := conn.QueryContext(ctx, `SELECT type, name, tbl_name, rootpage, sql FROM sqlite_schema ORDER BY rowid`)
	if err != nil {
		return "", obs.E(obs.Internal, "read the catalogue", err)
	}
	defer rows.Close()
	var vals []string
	for rows.Next() {
		var typ, name, table string
		var root sql.NullInt64
		var text sql.NullString
		if err := rows.Scan(&typ, &name, &table, &root, &text); err != nil {
			return "", obs.E(obs.Internal, "scan the catalogue", err)
		}
		if reservedName(table) || reservedName(name) && !strings.HasPrefix(strings.ToLower(name), "sqlite_autoindex_") || !s.access.CanRead(table) {
			continue
		}
		sqlText := "NULL"
		if text.Valid {
			sqlText = sqlquote.String(text.String)
		}
		vals = append(vals, "("+sqlquote.String(typ)+", "+sqlquote.String(name)+", "+sqlquote.String(table)+", "+strconv.FormatInt(root.Int64, 10)+", "+sqlText+")")
	}
	if err := rows.Err(); err != nil {
		return "", obs.E(obs.Internal, "read the catalogue", err)
	}
	if len(vals) == 0 {
		return "(SELECT NULL AS type, NULL AS name, NULL AS tbl_name, NULL AS rootpage, NULL AS sql WHERE 0)", nil
	}
	return "(SELECT column1 AS type, column2 AS name, column3 AS tbl_name, column4 AS rootpage, column5 AS sql FROM (VALUES " +
		strings.Join(vals, ", ") + "))", nil
}

// withCatalogue puts the catalogue the caller may see in place of every
// name of it in the plan's selects, and refuses a statement of another
// kind that names it. It reports whether any statement read it.
func (s *session) withCatalogue(ctx context.Context, conn *sql.Conn, p *plan) (bool, *answer.Refusal, error) {
	src := ""
	used := false
	for k := range p.stmts {
		did, ref, err := s.prepareCatalogue(ctx, conn, &p.stmts[k], k, len(p.stmts), &src)
		if err != nil || ref != nil {
			return false, ref, err
		}
		if did {
			used = true
		}
	}
	return used, nil, nil
}

// prepareCatalogue rewrites or refuses one statement that names SQLite's
// catalogue. In a non-DDL statement (INSERT, UPDATE, DELETE), a single-quoted
// string literal ('sqlite_master') is left alone so VALUES ('sqlite_master')
// still works; the closed catalogue in sqlguard refuses it if used as a table.
// In DDL (CREATE, ALTER, DROP), SQLite's real catalogue stays open for DDL
// housekeeping, so any token naming the catalogue—including a string spelling—
// is refused here.
func (s *session) prepareCatalogue(ctx context.Context, conn *sql.Conn, st *statement, idx, total int, src *string) (bool, *answer.Refusal, error) {
	named := false
	for _, t := range st.toks {
		if t.kind == tkString && !st.shapes() && !countable(*st) {
			continue
		}
		if namesCatalogue(t) {
			named = true
			break
		}
	}
	if !named {
		return false, nil, nil
	}
	if !countable(*st) {
		fix := answer.C("record", "tables")
		return false, &answer.Refusal{Code: obs.SQLNotAllowed, Fix: &fix,
			Why: which(idx, total) + " cannot be run here: " + sqlguard.CatalogueReason + " (sqlite_master). " + nothingApplied(total)}, nil
	}
	if *src == "" {
		var err error
		if *src, err = s.catalogueSource(ctx, conn); err != nil {
			return false, nil, err
		}
	}
	st.run = replaceCatalogue(*st, *src)
	return true, nil, nil
}

// replaceCatalogue is the statement's text with each table reference to
// the catalogue replaced by src, keeping the name as its alias so that
// sqlite_master.name still resolves. A string spelling ('sqlite_master')
// is left as it is: as a value it is a value, and as a table the closed
// catalogue refuses it.
func replaceCatalogue(st statement, src string) string {
	var b strings.Builder
	at := 0
	toks := st.toks
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind == tkString || !namesCatalogue(t) {
			continue
		}
		if i+1 < len(toks) && toks[i+1].text == "." {
			continue // a qualifier: sqlite_master.name
		}
		from := t.start
		if i >= 2 && toks[i-1].text == "." {
			if !strings.EqualFold(unquote(toks[i-2].text), "main") {
				continue // temp.sqlite_master: refused as another database
			}
			from = toks[i-2].start
		}
		repl := src
		if i+1 >= len(toks) || !hasAlias(toks[i+1]) {
			repl += " AS " + strings.ToLower(unquote(t.text))
		}
		b.WriteString(st.text[at:from])
		b.WriteString(repl)
		at = t.start + len(t.text)
	}
	b.WriteString(st.text[at:])
	return b.String()
}

func hasAlias(next token) bool {
	switch next.kind {
	case tkQuoted:
		return true
	case tkWord:
		return next.upper() == "AS" || !followsTable[next.upper()]
	}
	return false
}
