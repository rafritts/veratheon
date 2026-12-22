package record

import (
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
)

// A table belongs to the area whose table prefix starts its name, and that
// area's Grants decide who reads it. A CREATE TABLE whose name no prefix
// covers, or that names an area as if it were a schema (general.carriers),
// is refused with the same statement under a name that would land in an
// area the caller can write in: the fix is a different name, never a desk
// request.

// createdName is where the new table's name sits in a CREATE TABLE
// statement: the byte span of "[schema.]name" in st.text, the schema as
// written ("" when none) and the bare name.
type createdName struct {
	from, to     int
	schema, name string
}

// createTarget finds the name a CREATE [TEMP] TABLE [IF NOT EXISTS]
// statement creates; ok is false for any other statement.
func createTarget(st statement) (createdName, bool) {
	t := st.toks
	i := 0
	if i >= len(t) || t[i].upper() != "CREATE" {
		return createdName{}, false
	}
	i++
	if i < len(t) && (t[i].upper() == "TEMP" || t[i].upper() == "TEMPORARY") {
		i++
	}
	if i >= len(t) || t[i].upper() != "TABLE" {
		return createdName{}, false
	}
	i++
	if i+2 < len(t) && t[i].upper() == "IF" && t[i+1].upper() == "NOT" && t[i+2].upper() == "EXISTS" {
		i += 3
	}
	if i >= len(t) || (t[i].kind != tkWord && t[i].kind != tkQuoted) {
		return createdName{}, false
	}
	c := createdName{from: t[i].start, to: t[i].start + len(t[i].text), name: unquote(t[i].text)}
	if i+2 < len(t) && t[i+1].text == "." && (t[i+2].kind == tkWord || t[i+2].kind == tkQuoted) {
		c.schema, c.name = c.name, unquote(t[i+2].text)
		c.to = t[i+2].start + len(t[i+2].text)
	}
	return c, true
}

// renamedText is the call's whole SQL with statement i's new table named
// name instead; ok is false when the call ran a file or the statement
// cannot be found in the text.
func renamedText(p plan, i int, c createdName, name string) (string, bool) {
	if p.file != "" || i >= len(p.stmts) {
		return "", false
	}
	at := 0
	for k := 0; k <= i; k++ {
		j := strings.Index(p.text[at:], p.stmts[k].text)
		if j < 0 {
			return "", false
		}
		at += j
		if k < i {
			at += len(p.stmts[k].text)
		}
	}
	return p.text[:at+c.from] + sqlquote.Name(name) + p.text[at+c.to:], true
}

// namesUnder are the names the table could take instead: the same name
// under each prefix the caller may create with. When the statement named
// an area as a schema, that area's prefix comes first.
func (s *session) namesUnder(c createdName) []string {
	prefixes := s.access.CreatablePrefixes()
	if c.schema != "" {
		for _, ar := range s.access.Areas() {
			if strings.EqualFold(ar.Name, c.schema) && ar.TablePrefix != "" {
				for k, p := range prefixes {
					if p == ar.TablePrefix {
						prefixes = append([]string{p}, append(prefixes[:k:k], prefixes[k+1:]...)...)
					}
				}
			}
		}
	}
	base := c.name
	out := make([]string, 0, len(prefixes))
	for _, p := range prefixes {
		out = append(out, p+base)
	}
	return out
}

// unplacedCreate is the refusal for a CREATE TABLE whose name lands in no
// area, for every caller, rank included.
func (s *session) unplacedCreate(p plan, i, n int, c createdName) *answer.Refusal {
	r := &answer.Refusal{Code: obs.NoWriteGrant}
	shown := c.name
	if c.schema != "" {
		shown = c.schema + "." + c.name
		r.Code = obs.BadRequest
		r.Why = which(i, n) + " creates " + shown + ", but areas are not schemas: a table joins an area by its name starting with the area's table prefix (general_carriers, not general.carriers). "
	} else {
		r.Why = which(i, n) + " creates " + shown + ", a name no area's table prefix covers. A table belongs to the area whose table prefix starts its name, and that area's Grants decide who can read it; a table in no area could be read by nobody but the librarian. "
	}
	r.Why += nothingApplied(n)
	names := s.namesUnder(c)
	if len(names) == 0 {
		r.Why += " You can create tables in no area; ask for write on one."
		r.Fix = askFor("write on an area whose tables I can create")
		return r
	}
	r.Why += " Name it under an area you can write in: " + orList(names) + "."
	if text, ok := renamedText(p, i, c, names[0]); ok && len(text) <= 4*maxEmbedded {
		q := p
		q.text = text
		if call, ok := sameCall(q, "request_id", againRequestID(s.tx)); ok {
			r.Fix = &call
		}
	}
	return r
}

func orList(names []string) string {
	if len(names) > 4 {
		names = names[:4]
	}
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}
