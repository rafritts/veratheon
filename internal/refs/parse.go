// Package refs finds and resolves the references a note can carry: @ for a
// bot or a group, # for data (a note or a doc, a range of its lines, a
// version of it, a change between two versions, a table, a row). See ARCHITECTURE.md "References" and VERATHEON_APP.md
// "References in notes".
//
// Parsing knows only the syntax. Whether #finance/q3 is a note or a row of
// a table named finance is decided by Resolve, from what exists.
package refs

import (
	"regexp"
	"slices"
	"strconv"

	"github.com/rafritts/veratheon-tyrant/internal/store"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Ref is one reference as written.
type Ref struct {
	Sigil   byte   // '@' or '#'
	Name    string // "sales-bot", "finance/q3-summary", "sales_leads/1103"
	From    int    // first line of an L range, 0 when none
	To      int    // last line of an L range; equal to From for a single line
	Version int    // a vN suffix, 0 when none
	// VersionTo is the later version of a change, "v6..v7"; 0 when the
	// reference names one version or none.
	VersionTo int
	Line      int // the line of the text it was found on, 1-based
	Start     int // byte offset of the sigil in the text Parse was given
	// In is how many bytes the reference took when it was written as a
	// number in a table or queue, "#14 in sales_leads" (Name
	// "sales_leads/14", until Resolve finds it is a queue's item and makes
	// it "queues/sales_leads/14"), or "#3 in issues" (Name "issues/3");
	// 0 for every other form. Such text is a reference only when Resolve
	// finds what it names and the reader may see it; otherwise it is the
	// prose it reads as (Target.Prose).
	In int
	// Text is the reference as written in that form; "" for every other.
	Text string
	// Between is true for an issue a range names but does not write:
	// #issues/2 to #issues/4 of "#issues/1 to #issues/5". Start is the end
	// reference's; nothing in the text is this reference.
	Between bool
	// Relation is store.RelationReplacedBy when the words before it on
	// its line are "replaced by" or "superseded by", store.RelationReplaces
	// for "replaces" or "supersedes"; "" otherwise.
	Relation string
}

// String is the reference in its canonical written form.
func (r Ref) String() string {
	s := string(r.Sigil) + r.Name
	switch {
	case r.From > 0 && r.To > r.From:
		s += " L" + strconv.Itoa(r.From) + "-" + strconv.Itoa(r.To)
	case r.From > 0:
		s += " L" + strconv.Itoa(r.From)
	case r.Version > 0 && r.VersionTo > 0:
		s += " v" + strconv.Itoa(r.Version) + "..v" + strconv.Itoa(r.VersionTo)
	case r.Version > 0:
		s += " v" + strconv.Itoa(r.Version)
	}
	return s
}

// Written is the reference as its writer wrote it: "#14 in sales_leads"
// for that form, the canonical form for every other.
func (r Ref) Written() string {
	if r.In > 0 {
		return r.Text
	}
	return r.String()
}

// Parse returns the references in text, in order. Code (fenced blocks and
// inline spans) is skipped; "# " is a heading; @ inside an email address is
// not a reference; # followed by a digit is prose ("item #3"), except as
// "#14 in sales_leads", a number in a table, queue or issues; a name
// that runs into a placeholder ("#sales/outreach/<slug>") is a template.
func Parse(text string) []Ref {
	var out []Ref
	fence := ""
	offset := 0
	for i, line := range strings.Split(text, "\n") {
		lineStart := offset
		offset += len(line) + 1
		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) <= 3 {
			if f := fenceOf(trimmed); f != "" {
				switch {
				case fence == "":
					fence = f
				case strings.HasPrefix(f, fence):
					fence = ""
				}
				continue
			}
		}
		if fence != "" {
			continue
		}
		for _, r := range parseLine(line, i+1) {
			r.Start += lineStart
			out = append(out, r)
		}
	}
	return out
}

func fenceOf(s string) string {
	for _, c := range []byte{'`', '~'} {
		n := 0
		for n < len(s) && s[n] == c {
			n++
		}
		if n >= 3 {
			return s[:n]
		}
	}
	return ""
}

func parseLine(line string, lineNo int) []Ref {
	var out []Ref
	prevEnd := -1 // where the last reference read ended
	for i := 0; i < len(line); {
		c := line[i]
		if c == '`' {
			i = skipCode(line, i)
			continue
		}
		if (c == '@' || c == '#') && boundaryBefore(line, i) {
			r, n, ok := scan(line[i:])
			if !ok && c == '#' && !rangeEnd.MatchString(line[:i]) {
				r, n, ok = scanIn(line[i:])
			}
			if ok {
				r.Line, r.Start = lineNo, i
				if sigil := line[i]; sigil == '#' {
					r.Relation = store.RelationBefore(line[:i])
				}
				if len(out) > 0 && prevEnd >= 0 && rangeWord.MatchString(line[prevEnd:i]) {
					out = append(out, between(out[len(out)-1], r)...)
				}
				out = append(out, r)
				i += n
				prevEnd = i
				continue
			}
		}
		i++
	}
	return out
}

// skipCode returns the index after the inline code span opening at i, or
// i+run when the span is never closed (then the backticks are plain text).
func skipCode(line string, i int) int {
	run := 0
	for i+run < len(line) && line[i+run] == '`' {
		run++
	}
	closer := strings.Repeat("`", run)
	if j := strings.Index(line[i+run:], closer); j >= 0 {
		return i + run + j + run
	}
	return i + run
}

// boundaryBefore rejects a sigil glued to a word ("me@example.com",
// "C#"), a heading's run of #, an HTML entity and a Markdown anchor link.
func boundaryBefore(line string, i int) bool {
	if i == 0 {
		return true
	}
	prev, _ := utf8.DecodeLastRuneInString(line[:i])
	if unicode.IsLetter(prev) || unicode.IsDigit(prev) {
		return false
	}
	switch prev {
	case '#', '@', '&', '/', '_', '.', '-', '+', '%':
		return false
	case '(':
		return !(i >= 2 && line[i-2] == ']')
	}
	return true
}

// scan reads one reference at the start of s and how many bytes it took.
func scan(s string) (Ref, int, bool) {
	sigil := s[0]
	n := 1
	for n < len(s) {
		r, size := utf8.DecodeRuneInString(s[n:])
		if !nameRune(sigil, r) {
			break
		}
		n += size
	}
	// A name running into <, {, [ or … is a placeholder in a template
	// ("#sales/outreach/<slug>", "@{bot}"), not a reference to check.
	if n < len(s) {
		if r, _ := utf8.DecodeRuneInString(s[n:]); strings.ContainsRune(placeholderMarks, r) {
			return Ref{}, 0, false
		}
	}
	// End-of-sentence punctuation is not part of a name.
	for n > 1 && strings.ContainsRune("./-", rune(s[n-1])) {
		n--
	}
	name := s[1:n]
	if name == "" {
		return Ref{}, 0, false
	}
	first, _ := utf8.DecodeRuneInString(name)
	if unicode.IsDigit(first) || !(unicode.IsLetter(first) || unicode.IsDigit(first)) {
		return Ref{}, 0, false
	}
	r := Ref{Sigil: sigil, Name: name}
	if sigil == '#' {
		n += suffix(s[n:], &r)
	}
	return r, n, true
}

// inForm is a number in a table, queue or issues, as people write it:
// "#14 in sales_metro_businesses".
var inForm = regexp.MustCompile(`^#([1-9][0-9]{0,11}) in ([A-Za-z_][A-Za-z0-9_-]*)`)

// rangeEnd is the text before a number that ends a range: "#4 to #14 in
// sales_leads" speaks of rows 4 to 14, not of row 14 alone. "businesses #1, #2 and #4 to #14 in sales_metro_businesses" was read as
// citing row 14, and the shared-reference duplicate check matched an issue
// about that row. ("#4-#14" never gets here: a # after - is not a sigil.)
var rangeEnd = regexp.MustCompile(`(?i)(?:^|[^\pL\pN])#?[0-9]+\s*(?:to|through|thru|until|till|-|–|—|\.\.)\s*$`)

// rangeWord is what stands between the two ends of a range of issues:
// "#issues/1 to #issues/5". ("#issues/1-#issues/5" never gets here: a #
// after - is not a sigil; "#issues/1 - #issues/5" does.)
var rangeWord = regexp.MustCompile(`(?i)^\s*(?:to|through|thru|until|till|-|–|—|\.\.)\s*$`)

// MaxIssueRange is the most issues a range of issues expands to; a longer
// one is read as its two ends.
const MaxIssueRange = 20

// between is the issues a range from a to b names between its ends, each
// marked Between, when a and b are issues and the range is at most
// MaxIssueRange long. A reader of "#issues/1 to #issues/5" means five
// issues; reading two left issues 2 to 4 out of the references kept.
func between(a, b Ref) []Ref {
	from, okA := IssueNumber(a.Name)
	to, okB := IssueNumber(b.Name)
	if !okA || !okB || a.From+a.Version+b.From+b.Version != 0 || to <= from+1 || to-from+1 > MaxIssueRange {
		return nil
	}
	var out []Ref
	for n := from + 1; n < to; n++ {
		out = append(out, Ref{Sigil: '#', Name: IssuePrefix + strconv.FormatInt(n, 10), Line: b.Line, Start: b.Start, Between: true})
	}
	return out
}

// scanIn reads "#14 in sales_leads" at the start of s.
func scanIn(s string) (Ref, int, bool) {
	m := inForm.FindStringSubmatch(s)
	if m == nil {
		return Ref{}, 0, false
	}
	name := strings.TrimRight(m[2], "-")
	n := len("#"+m[1]+" in ") + len(name)
	if n < len(s) {
		if next, _ := utf8.DecodeRuneInString(s[n:]); unicode.IsLetter(next) || unicode.IsDigit(next) || strings.ContainsRune(placeholderMarks+"/", next) {
			return Ref{}, 0, false
		}
	}
	if strings.EqualFold(name, "issues") {
		return Ref{Sigil: '#', Name: IssuePrefix + m[1], In: n, Text: s[:n]}, n, true
	}
	return Ref{Sigil: '#', Name: name + "/" + m[1], In: n, Text: s[:n]}, n, true
}

// placeholderMarks open the part of a template a writer fills in.
const placeholderMarks = "<{[…"

func nameRune(sigil byte, r rune) bool {
	if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
		return true
	}
	return sigil == '#' && (r == '/' || r == '.')
}

// suffix reads " L21-34", " L21", " v7" or " v6..v7" after a # name.
func suffix(s string, r *Ref) int {
	if len(s) < 3 || s[0] != ' ' || (s[1] != 'L' && s[1] != 'v') {
		return 0
	}
	a, i := digits(s, 2)
	if a == 0 {
		return 0
	}
	b := a
	if s[1] == 'L' && i < len(s) && (s[i] == '-' || strings.HasPrefix(s[i:], "–")) {
		step := 1
		if s[i] != '-' {
			step = len("–")
		}
		if v, j := digits(s, i+step); v >= a {
			b, i = v, j
		}
	}
	to := 0
	if s[1] == 'v' && strings.HasPrefix(s[i:], "..") {
		j := i + 2
		if j < len(s) && s[j] == 'v' {
			j++
		}
		if v, k := digits(s, j); v > a {
			to, i = v, k
		}
	}
	if i < len(s) {
		if next, _ := utf8.DecodeRuneInString(s[i:]); unicode.IsLetter(next) || unicode.IsDigit(next) {
			return 0
		}
	}
	if s[1] == 'L' {
		r.From, r.To = a, b
	} else {
		r.Version, r.VersionTo = a, to
	}
	return i
}

func digits(s string, i int) (int, int) {
	v, j := 0, i
	for j < len(s) && j-i < 7 && s[j] >= '0' && s[j] <= '9' {
		v = v*10 + int(s[j]-'0')
		j++
	}
	return v, j
}

// ParseOne reads s as exactly one reference, as a bot passes it to look:
// "#finance/q3 L21-34", "@sales-bot".
func ParseOne(s string) (Ref, bool) {
	s = strings.TrimSpace(s)
	if s == "" || (s[0] != '@' && s[0] != '#') {
		return Ref{}, false
	}
	r, n, ok := scan(s)
	if !ok || n != len(s) {
		return Ref{}, false
	}
	r.Line = 1
	return r, true
}

// bareNumber is # and a number, which is prose unless written in a form
// that names a table, queue or issues.
var bareNumber = regexp.MustCompile(`#[0-9]+`)

// BareNumbers is each "#2" in text that is prose, not a reference, as
// written and at most once each: a writer who meant a row or an issue is
// told it linked nothing.
func BareNumbers(text string) []string {
	read := map[int]bool{}
	for _, r := range Parse(text) {
		read[r.Start] = true
	}
	var out []string
	for _, m := range bareNumber.FindAllStringIndex(text, -1) {
		w := text[m[0]:m[1]]
		if read[m[0]] || !boundaryBefore(text, m[0]) || slices.Contains(out, w) {
			continue
		}
		if m[1] < len(text) {
			if next, _ := utf8.DecodeRuneInString(text[m[1]:]); unicode.IsLetter(next) || next == '_' {
				continue
			}
		}
		out = append(out, w)
	}
	return out
}
