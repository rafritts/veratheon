package search

import (
	"sort"
	"strings"
)

// Passage is one line of a text that matched, with its number and where
// the matched words lie in Text.
type Passage struct {
	Line  int      // from 1
	Text  string   // the line, cut to the width asked, "…" marking a cut
	Marks [][2]int // byte offsets of matched words in Text
	terms []bool
}

// Covered says, for each term, whether text matches it: a word anywhere,
// a phrase as consecutive words.
func Covered(text string, terms []Term) []bool {
	toks := Tokens(text)
	out := make([]bool, len(terms))
	for i, t := range terms {
		out[i] = len(markTerm(toks, t)) > 0
	}
	return out
}

// markTerm is the token spans [from, to) of text that match t.
func markTerm(toks []Token, t Term) [][2]int {
	var spans [][2]int
	forms := append([][]string{t.Words}, t.Also...)
	for i := range toks {
		if t.Matches(toks[i].Text) {
			spans = append(spans, [2]int{i, i + 1})
			continue
		}
		for _, f := range forms {
			if len(f) < 2 || i+len(f) > len(toks) {
				continue
			}
			ok := true
			for k, w := range f {
				last := t.Prefix && k == len(f)-1 && strings.HasPrefix(toks[i+k].Text, w)
				if toks[i+k].Text != w && !last {
					ok = false
					break
				}
			}
			if ok {
				spans = append(spans, [2]int{i, i + len(f)})
				break
			}
		}
	}
	return spans
}

// Passages picks up to max lines of text that match the most terms, in
// the order they come, each cut to width bytes around its first match.
func Passages(text string, terms []Term, max, width int) []Passage {
	if max <= 0 || len(terms) == 0 {
		return nil
	}
	var found []Passage
	for n, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		toks := Tokens(line)
		p := Passage{Line: n + 1, Text: line, terms: make([]bool, len(terms))}
		for i, t := range terms {
			for _, s := range markTerm(toks, t) {
				p.terms[i] = true
				p.Marks = append(p.Marks, [2]int{toks[s[0]].Start, toks[s[1]-1].End})
			}
		}
		if len(p.Marks) > 0 {
			sort.Slice(p.Marks, func(a, b int) bool { return p.Marks[a][0] < p.Marks[b][0] })
			found = append(found, p)
		}
		if len(found) > 400 {
			break
		}
	}
	score := func(p Passage) int {
		n := 0
		for _, ok := range p.terms {
			if ok {
				n += 100
			}
		}
		return n + min(len(p.Marks), 9)
	}
	// The best lines, but each new one must add a term not yet shown when
	// one is left to add, so three lines show three terms, not one thrice.
	var picked []Passage
	shown := make([]bool, len(terms))
	for len(picked) < max && len(found) > 0 {
		best, bestScore := -1, -1
		for i, p := range found {
			s := score(p)
			for k, ok := range p.terms {
				if ok && !shown[k] {
					s += 1000
				}
			}
			if s > bestScore {
				best, bestScore = i, s
			}
		}
		p := found[best]
		for k, ok := range p.terms {
			shown[k] = shown[k] || ok
		}
		picked = append(picked, p)
		found = append(found[:best], found[best+1:]...)
	}
	sort.Slice(picked, func(a, b int) bool { return picked[a].Line < picked[b].Line })
	for i := range picked {
		picked[i] = picked[i].cut(width)
	}
	return picked
}

// cut trims the passage to width bytes, keeping its first match in view,
// and squeezes runs of spaces.
func (p Passage) cut(width int) Passage {
	text := p.Text
	lead := len(text) - len(strings.TrimLeft(text, " \t#>*-"))
	from, to := lead, len(text)
	if to-from > width && len(p.Marks) > 0 {
		if m := p.Marks[0][0]; m-from > width/3 {
			from = m - width/3
		}
	}
	for from < len(text) && from > 0 && text[from]&0xC0 == 0x80 {
		from++
	}
	if to-from > width {
		to = from + len(Clip(text[from:], width))
	}
	out := Passage{Line: p.Line}
	var b strings.Builder
	if from > lead {
		b.WriteString("…")
	}
	shift := b.Len() - from
	b.WriteString(text[from:to])
	if to < len(text) {
		b.WriteString("…")
	}
	out.Text = b.String()
	for _, m := range p.Marks {
		if m[0] >= from && m[1] <= to {
			out.Marks = append(out.Marks, [2]int{m[0] + shift, m[1] + shift})
		}
	}
	return out
}

// Marked is the passage with its matches between [ and ].
func (p Passage) Marked() string {
	var b strings.Builder
	at := 0
	for _, m := range p.Marks {
		if m[0] < at {
			continue
		}
		b.WriteString(p.Text[at:m[0]])
		b.WriteString("[" + p.Text[m[0]:m[1]] + "]")
		at = m[1]
	}
	b.WriteString(p.Text[at:])
	return strings.Join(strings.Fields(b.String()), " ")
}
