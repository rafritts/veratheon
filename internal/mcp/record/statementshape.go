package record

import (
	"strconv"
	"strings"
)

// StatementShape is the shape of SQL as an operational event may carry it
// (VERATHEON_APP.md section 11): keywords in capitals, every identifier
// replaced by t1, t2 (tables) or c1, c2 (anything else), every literal by ?,
// and punctuation kept. No name and no value a bot wrote survives, so it can
// leave the workspace. It reuses the tokenizer that splits statements, and
// costs one pass over the text. At most 2000 characters, cut with "…".
func StatementShape(sql string) string {
	toks := tokenize(sql)
	names := map[string]string{}
	nt, nc := 0, 0
	tableNext := false
	var b strings.Builder
	put := func(s string) {
		if b.Len() > 0 && s != "," && s != ";" && s != ")" && s != "." {
			if last := b.String(); last[len(last)-1] != '(' && last[len(last)-1] != '.' {
				b.WriteByte(' ')
			}
		}
		b.WriteString(s)
	}
	for i, t := range toks {
		if b.Len() > shapeMax {
			break
		}
		switch t.kind {
		case tkString, tkNumber:
			put("?")
			tableNext = false
		case tkSemi:
			put(";")
			tableNext = false
		case tkPunct:
			if shapePunct(t.text) {
				put(t.text)
			}
			if t.text != "," {
				tableNext = false
			}
		case tkWord, tkQuoted:
			up := t.upper()
			if up == "X" && i+1 < len(toks) && toks[i+1].kind == tkString && toks[i+1].start == t.start+1 {
				continue // x'ff', a blob literal: the string that follows is the ?
			}
			if t.kind == tkWord && strings.HasPrefix(t.text, "$") {
				put("?")
				continue
			}
			if t.kind == tkWord && sqliteKeywords[up] {
				put(up)
				tableNext = tableKeywords[up]
				continue
			}
			if t.kind == tkWord && i+1 < len(toks) && toks[i+1].text == "(" && sqliteFunctions[up] {
				put(up)
				continue
			}
			key := strings.ToLower(strings.Trim(t.text, "\"`[]"))
			short, ok := names[key]
			if !ok || (tableNext && short[0] != 't') {
				if tableNext {
					nt++
					short = "t" + strconv.Itoa(nt)
				} else {
					nc++
					short = "c" + strconv.Itoa(nc)
				}
				names[key] = short
			}
			put(short)
			tableNext = false
		}
	}
	out := b.String()
	if len(out) > shapeMax {
		out = out[:shapeMax-len("…")] + "…"
		// Never end inside a token, which could leave half a word.
		if i := strings.LastIndexByte(out[:len(out)-len("…")], ' '); i > 0 {
			out = out[:i] + " …"
		}
	}
	return out
}

const shapeMax = 2000

// shapePunct keeps operators made only of the characters an event's shape
// may hold.
func shapePunct(s string) bool {
	for _, c := range s {
		if !strings.ContainsRune("[] ,.;()*=<>!?+/|:%~^&@#{}-", c) {
			return false
		}
	}
	return true
}

// tableKeywords are followed by a table's name.
var tableKeywords = map[string]bool{"FROM": true, "JOIN": true, "INTO": true, "UPDATE": true, "TABLE": true,
	"EXISTS": false, "ON": false, "VIEW": true, "INDEX": false, "REFERENCES": true}

// sqliteKeywords are SQLite's keywords (sqlite.org/lang_keywords.html).
var sqliteKeywords = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range strings.Fields(`ABORT ACTION ADD AFTER ALL ALTER ALWAYS ANALYZE AND AS ASC ATTACH
	AUTOINCREMENT BEFORE BEGIN BETWEEN BY CASCADE CASE CAST CHECK COLLATE COLUMN COMMIT CONFLICT
	CONSTRAINT CREATE CROSS CURRENT CURRENT_DATE CURRENT_TIME CURRENT_TIMESTAMP DATABASE DEFAULT
	DEFERRABLE DEFERRED DELETE DESC DETACH DISTINCT DO DROP EACH ELSE END ESCAPE EXCEPT EXCLUDE
	EXCLUSIVE EXISTS EXPLAIN FAIL FILTER FIRST FOLLOWING FOR FOREIGN FROM FULL GENERATED GLOB GROUP
	GROUPS HAVING IF IGNORE IMMEDIATE IN INDEX INDEXED INITIALLY INNER INSERT INSTEAD INTERSECT INTO
	IS ISNULL JOIN KEY LAST LEFT LIKE LIMIT MATCH MATERIALIZED NATURAL NO NOT NOTHING NOTNULL NULL
	NULLS OF OFFSET ON OR ORDER OTHERS OUTER OVER PARTITION PLAN PRAGMA PRECEDING PRIMARY QUERY RAISE
	RANGE RECURSIVE REFERENCES REGEXP REINDEX RELEASE RENAME REPLACE RESTRICT RETURNING RIGHT
	ROLLBACK ROW ROWS SAVEPOINT SELECT SET TABLE TEMP TEMPORARY THEN TIES TO TRANSACTION TRIGGER
	UNBOUNDED UNION UNIQUE UPDATE USING VACUUM VALUES VIEW VIRTUAL WHEN WHERE WINDOW WITH WITHOUT
	INTEGER TEXT REAL BLOB NUMERIC`) {
		m[k] = true
	}
	return m
}()

// sqliteFunctions are built-in functions, kept by name when called.
var sqliteFunctions = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range strings.Fields(`ABS AVG CHANGES CHAR COALESCE COUNT DATE DATETIME GROUP_CONCAT HEX
	IFNULL IIF INSTR JSON JSON_EXTRACT JULIANDAY LENGTH LOWER LTRIM MAX MIN NULLIF PRINTF QUOTE
	RANDOM ROUND RTRIM STRFTIME SUBSTR SUBSTRING SUM TIME TOTAL TRIM TYPEOF UNIXEPOCH UPPER
	ROW_NUMBER RANK DENSE_RANK LAG LEAD FIRST_VALUE LAST_VALUE NTILE`) {
		m[k] = true
	}
	return m
}()
