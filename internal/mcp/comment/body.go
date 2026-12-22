package comment

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/refcheck"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// MaxBody is the most bytes one comment carries.
const MaxBody = limits.CommentBodyBytes

// maxRefs is the most references one comment stores and checks.
const maxRefs = limits.CommentRefs

// body is what a comment's text names: its references in canonical form,
// whom it mentions with @, and what the checked: line says about them.
type body struct {
	refs     []string
	mentions string
	finding  string
	absent   []string      // row references whose row the writer cannot see now
	found    []refs.Target // what each stored reference names
}

// Text is what a piece of discussion names, read as a comment's body is
// read: its references in canonical form, what each names, whom it
// mentions with @ (" p:<id> g:<name> "), and the checked: line's words on
// them. The issue verb reads an issue's text and comments with it.
type Text struct {
	Refs     []string
	Found    []refs.Target
	Mentions string
	Finding  string
}

// ReadText reads text's references, checking at most max of them.
func ReadText(ctx context.Context, tx *workspace.Tx, gate *grantcheck.Gate, text string, max int) (Text, error) {
	b, err := readRefs(ctx, tx, gate, text, max)
	return Text{Refs: b.refs, Found: b.found, Mentions: b.mentions, Finding: b.finding}, err
}

// bodyArg reads a comment's text.
func bodyArg(text string, required bool) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" && required {
		return "", obs.E(obs.BadRequest, "argument body is required: say what you want done", nil)
	}
	if len(text) > MaxBody {
		return "", obs.Ef(obs.BadRequest, nil, "argument body is over %d bytes; put long material in a note and reference it with #path", MaxBody)
	}
	return text, nil
}

// readBody finds and resolves the references in text. Only references that
// name something are stored; the rest are reported, with the nearest name.
func readBody(ctx context.Context, tx *workspace.Tx, gate *grantcheck.Gate, text string) (body, error) {
	return readRefs(ctx, tx, gate, text, maxRefs)
}

func readRefs(ctx context.Context, tx *workspace.Tx, gate *grantcheck.Gate, text string, max int) (body, error) {
	var b body
	found, skipped := []refs.Target{}, 0
	seen := map[string]bool{}
	rs := &refs.Resolver{Conn: tx.Conn, Readable: gate.Readable, Sees: grantcheck.Sees(tx)}
	mentions := map[string]bool{}
	for _, r := range refs.Parse(text) {
		key := r.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(found) >= max {
			skipped++
			continue
		}
		t, err := rs.Resolve(ctx, r)
		if err != nil {
			return body{}, err
		}
		// "#14 in leads" that names nothing the writer sees is prose; one
		// that does is kept as the reference it is, #leads/14.
		if t.Prose() || t.Ref.String() != key && seen[t.Ref.String()] {
			continue
		}
		key = t.Ref.String()
		seen[key] = true
		found = append(found, t)
		switch t.What {
		case refs.Missing:
			continue
		case refs.Row:
			there, err := grantcheck.RowVisible(ctx, tx, t.Table, t.RowID)
			if err != nil {
				return body{}, err
			}
			if !there {
				b.absent = append(b.absent, key)
			}
		case refs.Principal:
			mentions["p:"+t.Principal.ID] = true
		case refs.Group:
			mentions["g:"+t.Group.Name] = true
		}
		b.refs = append(b.refs, key)
		b.found = append(b.found, t)
	}
	if len(mentions) > 0 {
		var ms []string
		for m := range mentions {
			ms = append(ms, m)
		}
		sort.Strings(ms)
		b.mentions = " " + strings.Join(ms, " ") + " "
	}
	b.finding = refsFinding(found, b.absent, skipped)
	miss, err := nearMisses(ctx, rs, text)
	if err != nil {
		return body{}, err
	}
	if miss != "" {
		b.finding = strings.TrimPrefix(b.finding+" · "+miss, " · ")
	}
	return b, nil
}

// refsFinding is the checked: line's word on references, as a note write
// says it: "#general/plan found", "#general/plan found, 1 not found
// (@sales-bto; nearest: @sales-bot)", and "" when the text has none.
// absent are row references whose row the writer cannot see now, as a
// note write says them.
func refsFinding(found []refs.Target, absent []string, skipped int) string {
	if len(found) == 0 {
		return ""
	}
	var ok, missing []string
	n := 0
	for _, t := range found {
		w := t.Ref.String()
		if t.What != refs.Missing {
			if !slices.Contains(absent, w) {
				ok = append(ok, w)
			}
			continue
		}
		if refs.Placeholder(w) {
			continue // template text such as #id, not a name that was missed
		}
		n++
		if h := t.Hint(); h != "" {
			w += "; " + h
		}
		if len(missing) < 3 {
			missing = append(missing, w)
		}
	}
	var parts []string
	if len(ok) > 0 {
		parts = append(parts, refcheck.FoundRefs(ok))
	}
	if len(absent) > 0 {
		parts = append(parts, refcheck.AbsentRows(absent))
	}
	if n > 0 {
		parts = append(parts, itoa(n)+" not found ("+strings.Join(missing, " · ")+"); they stay plain text")
	}
	if skipped > 0 {
		parts = append(parts, itoa(skipped)+" more not checked")
	}
	return strings.Join(parts, ", ")
}

// mentions reports whether a comment's mentions name the principal or one
// of its groups.
func mentions(m, principalID string, groups []string) bool {
	if m == "" {
		return false
	}
	if strings.Contains(m, " p:"+principalID+" ") {
		return true
	}
	for _, g := range groups {
		if strings.Contains(m, " g:"+g+" ") {
			return true
		}
	}
	return false
}
