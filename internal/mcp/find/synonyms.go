package find

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// SynonymsPath is the Convention that tells find which words the
// workspace treats as the same: one line per set, "refund = money back,
// chargeback". Every word or phrase on a line also finds the others.
const SynonymsPath = note.ConventionsFolder + "search-synonyms"

// maxSynonyms is the most other forms one term takes from the Convention.
const maxSynonyms = 6

// synonyms adds to each term the other forms the synonyms Convention
// gives it, when there is one the caller may read, and says which terms
// gained what.
func (s *searcher) synonyms(ctx context.Context, terms []search.Term) ([]search.Term, []string, error) {
	if len(terms) == 0 {
		return terms, nil, nil
	}
	n, err := store.NoteByPath(ctx, s.tx.Conn, SynonymsPath)
	if obs.CodeOf(err) == obs.NotFound {
		return terms, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	s.synonymsHeld = true
	if ok, err := s.gate.Readable(SynonymsPath); err != nil || !ok {
		return terms, nil, err
	}
	sets := readSynonyms(n.Body)
	out := make([]search.Term, len(terms))
	var related []string
	for i, t := range terms {
		out[i] = t
		key := strings.Join(t.Words, " ")
		var added []string
		for _, set := range sets {
			if !holds(set, key) {
				continue
			}
			for _, f := range set {
				if !same(f, key) && len(out[i].Also) < maxSynonyms {
					out[i].Also = append(out[i].Also, strings.Fields(f))
					added = append(added, f)
				}
			}
		}
		if len(added) > 0 {
			related = append(related, t.Text+" → "+strings.Join(added, ", "))
		}
	}
	return out, related, nil
}

// readSynonyms reads the Convention's lines: words or phrases split by =
// and commas, each folded as the index folds them. Other lines (a
// heading, prose) hold no = and are passed over.
func readSynonyms(body string) [][]string {
	var sets [][]string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimLeft(strings.TrimSpace(line), "-* ")
		if !strings.Contains(line, "=") {
			continue
		}
		var set []string
		for _, part := range strings.FieldsFunc(line, func(r rune) bool { return r == '=' || r == ',' }) {
			if w := search.Words(part); len(w) > 0 {
				set = append(set, strings.Join(w, " "))
			}
		}
		if len(set) > 1 {
			sets = append(sets, set)
		}
	}
	return sets
}

func holds(set []string, key string) bool {
	for _, f := range set {
		if same(f, key) {
			return true
		}
	}
	return false
}

// same says whether two forms are one: equal, or forms of one word
// ("refunds", "refund").
func same(a, b string) bool {
	if a == b {
		return true
	}
	return !strings.Contains(a, " ") && !strings.Contains(b, " ") && search.SameWord(a, b)
}
