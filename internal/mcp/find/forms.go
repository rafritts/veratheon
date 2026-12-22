package find

import (
	"context"
	"sort"

	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A word matches itself and its inflections (search.Key): the forms are
// read from the index's own vocabulary, so the index is not built
// differently for them and a form nobody wrote costs nothing.

// maxForms is the most index words one word matches as its forms; past it
// the commonest are kept. maxFormScan bounds the vocabulary read for one
// word: those beginning with its root.
const (
	maxForms    = 16
	maxFormScan = 5000
)

// inflect gives each single, unquoted word of terms its forms.
func (s *searcher) inflect(ctx context.Context, terms []search.Term) ([]search.Term, error) {
	out := make([]search.Term, len(terms))
	for i, t := range terms {
		var err error
		if out[i], err = s.inflectOne(ctx, t); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *searcher) inflectOne(ctx context.Context, t search.Term) (search.Term, error) {
	if t.Prefix || t.Exact || t.Phrase() || !search.Inflects(t.Words[0]) {
		return t, nil
	}
	forms, err := s.formsOf(ctx, t.Words[0])
	t.Forms = forms
	return t, err
}

// formsOf is w and the index words that are forms of it, w first.
func (s *searcher) formsOf(ctx context.Context, w string) ([]string, error) {
	if f, ok := s.forms[w]; ok {
		return f, nil
	}
	root := search.Root(w)
	docs := map[string]int64{w: 1 << 62}
	if len(root) >= 3 {
		to := root[:len(root)-1] + string(root[len(root)-1]+1)
		for _, vocab := range []string{store.VocabItems, store.VocabRows} {
			terms, err := store.VocabTerms(ctx, s.tx.Conn, vocab, root, to, maxFormScan)
			if err != nil {
				return nil, err
			}
			for _, v := range terms {
				if search.SameWord(w, v.Term) {
					docs[v.Term] += v.Docs
				}
			}
		}
	}
	forms := make([]string, 0, len(docs))
	for f := range docs {
		forms = append(forms, f)
	}
	sort.Slice(forms, func(i, j int) bool {
		if docs[forms[i]] != docs[forms[j]] {
			return docs[forms[i]] > docs[forms[j]]
		}
		return forms[i] < forms[j]
	})
	if len(forms) > maxForms {
		forms = forms[:maxForms]
	}
	s.forms[w] = forms
	return forms, nil
}
