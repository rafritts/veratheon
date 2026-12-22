package store

import (
	"context"
	"database/sql"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Relations a reference can carry (v_refs.relation): the words just
// before it on its line say the note holding it is replaced by what it
// names, or replaces it.
const (
	RelationReplacedBy = "replaced_by"
	RelationReplaces   = "replaces"
)

// relationWords are the words that give a reference a relation, as they
// end the text before it.
var relationWords = []struct{ words, relation string }{
	{"replaced by", RelationReplacedBy}, {"superseded by", RelationReplacedBy},
	{"replaces", RelationReplaces}, {"supersedes", RelationReplaces},
}

// RelationBefore is the relation the text before a reference on its line
// gives it: "Archived: replaced by " gives RelationReplacedBy. Spaces and
// a colon may stand between the words and the reference; the words must
// start a word.
func RelationBefore(before string) string {
	t := strings.TrimRight(before, " \t:")
	for _, rw := range relationWords {
		n := len(rw.words)
		if len(t) < n || !strings.EqualFold(t[len(t)-n:], rw.words) {
			continue
		}
		if rest := t[:len(t)-n]; rest != "" {
			if r, _ := utf8.DecodeLastRuneInString(rest); unicode.IsLetter(r) || unicode.IsDigit(r) {
				continue
			}
		}
		return rw.relation
	}
	return ""
}

// Replacement is a reference with a relation in the current version of a
// live note at Path, to Name.
type Replacement struct {
	Path, Name, Relation string
}

// Replacements is every reference with a relation in the current version
// of a live note.
func Replacements(ctx context.Context, conn *sql.Conn) ([]Replacement, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT n.path, r.name, r.relation FROM v_refs r
		 JOIN v_notes n ON n.id = r.note_id AND n.version = r.version AND n.removed = 0
		 WHERE r.relation <> '' AND r.sigil = '#' ORDER BY n.path, r.line`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list replaced references", err)
	}
	defer rows.Close()
	var out []Replacement
	for rows.Next() {
		var r Replacement
		if err := rows.Scan(&r.Path, &r.Name, &r.Relation); err != nil {
			return nil, obs.E(obs.Internal, "read replaced reference", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FillRelations sets the relation of the references already stored for
// the current version of every live note, after migration 0121 added the
// column: the stored references are read with each line that holds them.
func FillRelations(ctx context.Context, conn *sql.Conn) error {
	type ref struct {
		note    int64
		version int
		written string
		name    string
		body    string
	}
	rows, err := conn.QueryContext(ctx,
		`SELECT n.id, n.version, r.written, r.name, n.body FROM v_notes n
		 JOIN v_refs r ON r.note_id = n.id AND r.version = n.version AND r.sigil = '#'
		 WHERE n.removed = 0 AND (n.body LIKE '%replace%' OR n.body LIKE '%supersede%')`)
	if err != nil {
		return obs.E(obs.Internal, "read references to fill", err)
	}
	var found []ref
	for rows.Next() {
		var r ref
		if err := rows.Scan(&r.note, &r.version, &r.written, &r.name, &r.body); err != nil {
			rows.Close()
			return obs.E(obs.Internal, "read reference to fill", err)
		}
		found = append(found, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return obs.E(obs.Internal, "read references to fill", err)
	}
	for _, r := range found {
		rel := relationIn(r.body, r.name)
		if rel == "" {
			continue
		}
		if _, err := conn.ExecContext(ctx, `UPDATE v_refs SET relation = ? WHERE note_id = ? AND version = ? AND written = ?`,
			rel, r.note, r.version, r.written); err != nil {
			return obs.E(obs.Internal, "fill reference relation", err)
		}
	}
	return nil
}

// relationIn is the relation of the first #name in body that has one.
func relationIn(body, name string) string {
	for _, line := range strings.Split(body, "\n") {
		for from := 0; ; {
			i := strings.Index(line[from:], "#"+name)
			if i < 0 {
				break
			}
			at := from + i
			end := at + 1 + len(name)
			if end < len(line) && nameContinues(line[end]) {
				from = end
				continue
			}
			if rel := RelationBefore(line[:at]); rel != "" {
				return rel
			}
			from = end
		}
	}
	return ""
}

// nameContinues says whether a byte after #name would make it a longer
// name: then this is not the reference.
func nameContinues(c byte) bool {
	return c == '/' || c == '_' || c == '-' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
