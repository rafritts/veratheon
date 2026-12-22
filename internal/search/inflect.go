package search

import "strings"

// A word of a search matches itself and its inflections: "invoice",
// "invoices", "invoiced", "invoicing" are one word, and "freeze",
// "appliances", "reference" are not "free", "apple", "referral". An
// earlier stemmer cut words to a stem and matched it as a prefix, which
// turned "free" into "freeze" and "apple" into "appliances" (search bench
// v2). The rule now: a word matches the index words with the same Key;
// a prefix is matched only when the bot writes one (ab*).

// Key is a word with its inflectional ending taken off, so that the forms
// of one word share it: plural and third-person -s/-es/-ies, past -ed/-ied,
// -ing, a doubled final consonant, a final e. It is a label for comparing
// words, not a word to show. A word with a digit, or shorter than three
// letters, is its own key.
func Key(w string) string {
	if len(w) < 3 || !alpha(w) || keepS[w] {
		return w
	}
	k := w
	switch n := len(w); {
	case strings.HasSuffix(w, "ies") && n > 4:
		k = w[:n-3] + "y"
	case strings.HasSuffix(w, "ied") && n > 4:
		k = w[:n-3] + "y"
	case strings.HasSuffix(w, "sses"):
		k = w[:n-2]
	case hasAny(w, "ches", "shes", "xes", "zes") && n > 4:
		k = w[:n-2]
	case strings.HasSuffix(w, "s") && !hasAny(w, "ss", "us", "is") && n > 3:
		k = w[:n-1]
	case strings.HasSuffix(w, "ing") && n-3 >= 3:
		k = w[:n-3]
	case strings.HasSuffix(w, "eed") && n < 6:
		// need, feed, seed: the ending is the word's own.
	case strings.HasSuffix(w, "ed") && n-2 >= 3:
		k = w[:n-2]
	case strings.HasSuffix(w, "ed"):
		k = w[:n-1] // owed, used
	}
	if n := len(k); n > 3 && k[n-1] == 'e' {
		k = k[:n-1]
	}
	// stopped, stopping: the consonant doubled before the ending. A word
	// that ends doubled with no ending taken off is undoubled only for the
	// doubles English words end in (fill, class, staff, buzz), so its forms
	// agree; zirconn is a misspelling of zircon, not a form of it.
	if n := len(k); n > 3 && k[n-1] == k[n-2] && !vowel(k[n-1]) && (k != w || strings.IndexByte("lsfz", k[n-1]) >= 0) {
		k = k[:n-1]
	}
	return k
}

// Root is the start every inflection of w shares, for reading the forms
// from the index's vocabulary: Key without a final y, which an inflection
// may turn to i ("apply", "applies").
func Root(w string) string {
	k := Key(w)
	if n := len(k); n > 3 && k[n-1] == 'y' {
		return k[:n-1]
	}
	return k
}

// Inflects says whether a word is matched by its inflections at all:
// words of letters only, three or more of them.
func Inflects(w string) bool { return len(w) >= 3 && alpha(w) && !keepS[w] }

// SameWord says whether two folded words are forms of one.
func SameWord(a, b string) bool {
	if a == b {
		return true
	}
	return Inflects(a) && Inflects(b) && Key(a) == Key(b)
}

// keepS are words whose final s is not an ending.
var keepS = map[string]bool{
	"news": true, "series": true, "species": true, "physics": true, "always": true, "perhaps": true,
	"lens": true, "gas": true, "yes": true, "this": true, "thus": true, "plus": true, "bias": true,
	"alias": true, "atlas": true, "canvas": true, "chaos": true, "was": true, "has": true, "does": true,
	"its": true, "status": true, "analysis": true, "basis": true, "crisis": true, "versus": true,
}

func hasAny(w string, ends ...string) bool {
	for _, e := range ends {
		if strings.HasSuffix(w, e) {
			return true
		}
	}
	return false
}

func vowel(c byte) bool { return strings.IndexByte("aeiou", c) >= 0 }
