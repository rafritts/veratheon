// Package search reads a bot's search words the way the index reads text,
// with no database: it splits and folds words as SQLite's unicode61
// tokenizer does, drops stop-words, stems, writes the FTS5 expression for
// each word or phrase (only ever quoted tokens, so nothing a bot sends is
// read as FTS5 syntax), finds near spellings, and picks the passages of a
// text that matched, with line numbers. find runs it against the index
// and decides what the caller may see.
package search

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Token is one word of a text: folded, and where it lies in the original.
type Token struct {
	Text       string
	Start, End int // byte offsets in the original text
}

// Tokens splits text into words as the index does: runs of letters and
// digits, lower-cased, with diacritics removed. Everything else separates.
func Tokens(text string) []Token {
	var out []Token
	start := -1
	var b strings.Builder
	for i, r := range text {
		if isWordRune(r) {
			if start < 0 {
				start = i
				b.Reset()
			}
			b.WriteString(foldRune(r))
			continue
		}
		if start >= 0 {
			out = append(out, Token{Text: b.String(), Start: start, End: i})
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, Token{Text: b.String(), Start: start, End: len(text)})
	}
	return out
}

// Words is the folded words of text.
func Words(text string) []string {
	toks := Tokens(text)
	out := make([]string, len(toks))
	for i, t := range toks {
		out[i] = t.Text
	}
	return out
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Co, r) || unicode.Is(unicode.Mn, r)
}

// foldRune lower-cases a letter and takes off its diacritic, for the
// letters of the Latin scripts; a combining mark folds to nothing.
func foldRune(r rune) string {
	if unicode.Is(unicode.Mn, r) {
		return ""
	}
	r = unicode.ToLower(r)
	if r < 0x80 {
		return string(r)
	}
	if f, ok := folds[r]; ok {
		return f
	}
	return string(r)
}

var folds = func() map[rune]string {
	m := map[rune]string{}
	groups := map[string]string{
		"a": "àáâãäåāăą", "c": "çćĉċč", "d": "ďđ", "e": "èéêëēĕėęě", "g": "ĝğġģ", "h": "ĥħ",
		"i": "ìíîïĩīĭįı", "j": "ĵ", "k": "ķ", "l": "ĺļľŀł", "n": "ñńņňŉ", "o": "òóôõöøōŏő",
		"r": "ŕŗř", "s": "śŝşšș", "t": "ţťŧț", "u": "ùúûüũūŭůűų", "w": "ŵ", "y": "ýÿŷ", "z": "źżž",
	}
	for to, from := range groups {
		for _, r := range from {
			m[r] = to
		}
	}
	return m
}()

// Fold is a word folded as the index folds it.
func Fold(word string) string { return strings.Join(Words(word), "") }

// Clip cuts s to at most n bytes on a character boundary.
func Clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// alpha says whether a word is letters only.
func alpha(w string) bool {
	for _, r := range w {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return w != ""
}
