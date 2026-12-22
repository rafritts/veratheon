// Package sqlquote writes names and text values into SQLite statements.
package sqlquote

import "strings"

// Ident is a table or column name double-quoted, for SQL the service runs
// itself: any name is safe this way, keyword or not.
func Ident(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// Name is a table or column name for SQL a bot reads or sends: bare when it
// is a plain name and not a keyword, so the call stays easy to read, and
// double-quoted otherwise.
func Name(name string) string {
	plain := name != ""
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || i > 0 && c >= '0' && c <= '9') {
			plain = false
			break
		}
	}
	if plain && !keyword[strings.ToUpper(name)] {
		return name
	}
	return Ident(name)
}

// String is a text value as a single-quoted SQL literal.
func String(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// keyword are the SQLite keywords a bot is likeliest to use as a name and
// that SQLite will not always take unquoted.
var keyword = map[string]bool{
	"ADD": true, "ALL": true, "ALTER": true, "AND": true, "AS": true, "BETWEEN": true, "BY": true, "CASE": true,
	"CHECK": true, "COLLATE": true, "COLUMN": true, "CONSTRAINT": true, "CREATE": true, "DEFAULT": true,
	"DELETE": true, "DISTINCT": true, "DROP": true, "ELSE": true, "END": true, "EXISTS": true, "FROM": true,
	"GROUP": true, "HAVING": true, "IN": true, "INDEX": true, "INSERT": true, "INTO": true, "IS": true,
	"JOIN": true, "KEY": true, "LIMIT": true, "NOT": true, "NULL": true, "OFFSET": true, "ON": true, "OR": true,
	"ORDER": true, "PRIMARY": true, "REFERENCES": true, "SELECT": true, "SET": true, "TABLE": true, "THEN": true,
	"TO": true, "UNION": true, "UNIQUE": true, "UPDATE": true, "USING": true, "VALUES": true, "WHEN": true,
	"WHERE": true, "WITH": true,
}
