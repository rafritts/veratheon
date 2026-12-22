package search

import (
	"strings"
	"unicode"
)

// Term is one thing a search looks for: a word, or a phrase whose words
// must stand together in order. A hit's coverage is how many of a query's
// terms it matches.
type Term struct {
	Text   string     // as the bot wrote it
	Words  []string   // folded; more than one is a phrase
	Exact  bool       // quoted, or a phrase: no stemming, no prefix
	Also   [][]string // other forms that count as this term: synonyms
	Fixed  string     // the bot's word, when Words is a correction of it
	Joined bool       // a phrase made of one written word ("on-call", an email)
	Prefix bool       // written with a trailing *: any word that begins so
	// Begun is set when the word was read as the start of a longer one
	// though written without *: an identifier's start (a91f3e2 of a
	// sha) that no word of the index is whole.
	Begun bool
	// Forms is the word and its inflections as the index holds them, for
	// a single word that is not Exact; set by the searcher from the
	// index's vocabulary. Empty matches the word alone.
	Forms []string
	Date  bool // a date written 2026-11 or 2026-11-09: one term, a phrase of its numbers
}

// Phrase says whether the term is several words standing together.
func (t Term) Phrase() bool { return len(t.Words) > 1 }

// Query is a bot's search, read.
type Query struct {
	Terms   []Term   // each one counts towards coverage
	Ignored []string // stop-words left out
	Dropped []string // words past the limit
	// Operators is OR, AND and NOT as written in capitals: not read as
	// operators, and said so.
	Operators []string
}

// Parse reads q: quoted text is a phrase matched exactly; a word with
// punctuation inside ("on-call", "a.b@c.com", "ops/README_v2.md") is a
// phrase of its parts; stop-words are left out unless nothing else is
// left; at most max terms are kept.
func Parse(q string, max int) Query {
	var out Query
	var stops, ops []Term
	for _, piece := range pieces(q) {
		words := Words(piece.text)
		if len(words) == 0 {
			continue
		}
		if !piece.quoted && operators[piece.text] {
			ops = append(ops, Term{Text: piece.text, Words: words})
			continue
		}
		t := Term{Text: piece.text, Words: words, Exact: piece.quoted || len(words) > 1, Joined: !piece.quoted && len(words) > 1,
			Prefix: piece.prefix && len(words) == 1 && len([]rune(words[0])) >= 2, Date: isDate(piece.text)}
		if t.Date {
			// 2026-1* is any month from 10 to 12; 2026-11 needs no *.
			t.Prefix = piece.prefix || strings.HasSuffix(piece.text, "*")
		}
		if !piece.quoted && allStop(words) {
			stops = append(stops, t)
			continue
		}
		out.Terms = append(out.Terms, t)
	}
	if len(out.Terms) == 0 && len(stops) == 0 {
		out.Terms = ops // "OR" alone is a word to look for
	} else {
		for _, o := range ops {
			if !contains(out.Operators, o.Text) {
				out.Operators = append(out.Operators, o.Text)
			}
		}
	}
	if len(out.Terms) == 0 {
		out.Terms = stops
	} else {
		for _, s := range stops {
			out.Ignored = append(out.Ignored, s.Text)
		}
	}
	out.Terms = dedupe(out.Terms)
	if len(out.Terms) > max {
		for _, t := range out.Terms[max:] {
			out.Dropped = append(out.Dropped, t.Text)
		}
		out.Terms = out.Terms[:max]
	}
	return out
}

// operators are the words a bot may write meaning a query operator.
var operators = map[string]bool{"OR": true, "AND": true, "NOT": true}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// IDStart says whether a folded word looks like the start of an
// identifier (a sha, a ticket or build number): hex of six or more with a
// digit in it, or letters and digits mixed, five or more. Such a word that
// no word of the index is whole is read as the start of one; an ordinary
// word never is, unless written with *.
func IDStart(w string) bool {
	n := len([]rune(w))
	var hex, digit, letter = true, false, false
	for _, r := range w {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r >= 'a' && r <= 'f':
			letter = true
		case unicode.IsLetter(r):
			letter, hex = true, false
		default:
			return false
		}
	}
	return (hex && digit && n >= 6) || (letter && digit && n >= 5)
}

// Term reads one value of any= or not=: a word or a phrase, never split.
func ReadTerm(s string) (Term, bool) {
	s = strings.TrimSpace(strings.Trim(strings.TrimSpace(s), `"`))
	words := Words(s)
	if len(words) == 0 {
		return Term{}, false
	}
	return Term{Text: s, Words: words, Exact: len(words) > 1}, true
}

// isDate says whether a written word is a date of year and month, and
// day if any: 2026-11, 2026-11-09, 2026-1* (a trailing * already taken
// off). A date is matched as the phrase of its numbers, as the index splits
// it, so 2026-11 finds 2026-11-09 and nothing is parsed from prose.
func isDate(s string) bool {
	parts := strings.Split(strings.TrimSuffix(strings.TrimSpace(s), "*"), "-")
	if len(parts) < 2 || len(parts) > 3 || len(parts[0]) != 4 {
		return false
	}
	for i, p := range parts {
		if p == "" || len(p) > 4 || (i > 0 && len(p) > 2) {
			return false
		}
		for _, r := range p {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

type piece struct {
	text   string
	quoted bool
	prefix bool
}

// pieces splits q at spaces, keeping quoted text whole. An unclosed quote
// runs to the end.
func pieces(q string) []piece {
	var out []piece
	var b strings.Builder
	quoted := false
	flush := func(asQuote bool) {
		s := strings.TrimSpace(b.String())
		b.Reset()
		if s == "" {
			return
		}
		if asQuote {
			out = append(out, piece{text: s, quoted: true})
			return
		}
		for _, f := range strings.Fields(s) {
			out = append(out, piece{text: trimEdges(f), prefix: strings.HasSuffix(f, "*")})
		}
	}
	for _, r := range q {
		switch {
		case r == '"' || r == '“' || r == '”':
			flush(quoted)
			quoted = !quoted
		default:
			b.WriteRune(r)
		}
	}
	flush(quoted)
	return out
}

// trimEdges takes punctuation off a word's ends ("rota?", "(billing)"),
// and a contraction's ending ("company's", "who's"), so only punctuation
// inside a word joins it into a phrase.
func trimEdges(w string) string {
	w = strings.TrimFunc(w, func(r rune) bool { return !isWordRune(r) })
	w = strings.ReplaceAll(w, "’", "'")
	for _, end := range contractions {
		if len(w) > len(end) && strings.EqualFold(w[len(w)-len(end):], end) {
			return w[:len(w)-len(end)]
		}
	}
	return w
}

// contractions are the endings trimEdges takes off.
var contractions = []string{"'s", "'re", "'ve", "'ll", "'d", "'m"}

func allStop(words []string) bool {
	for _, w := range words {
		if !IsStop(w) {
			return false
		}
	}
	return true
}

func dedupe(ts []Term) []Term {
	seen := map[string]bool{}
	out := ts[:0]
	for _, t := range ts {
		k := strings.Join(t.Words, " ")
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, t)
	}
	return out
}

// Number says whether q is only digits, as a bot might send q=1042.
func Number(q string) bool {
	q = strings.TrimSpace(q)
	for _, r := range q {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return q != ""
}
