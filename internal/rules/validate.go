package rules

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Limits on what a Rule may hold, so one Rule never makes a write slow.
const (
	maxPattern  = 200
	maxText     = 500
	maxHeadings = 20
	maxSources  = 20
	maxColumns  = 10
	maxValues   = 100
)

// ParseKind reads a kind as a bot writes it.
func ParseKind(s string) (Kind, bool) {
	k := Kind(strings.ToLower(strings.TrimSpace(s)))
	return k, slices.Contains(Kinds, k)
}

// Normalize checks a Rule's parameters for its kind, keeping only those
// the kind reads, and fills in the defaults. The error is an
// obs.BadRequest naming the argument at fault.
func Normalize(k Kind, p Params) (Params, error) {
	bad := func(msg string) (Params, error) { return Params{}, obs.E(obs.BadRequest, msg, nil) }
	var out Params
	switch k {
	case Accepts:
		if len(p.Kinds) == 0 {
			return bad("argument kinds is required for an accepts Rule: note, doc or both")
		}
		for _, s := range p.Kinds {
			s = strings.ToLower(strings.TrimSpace(s))
			if !slices.Contains(ItemKinds, s) {
				return bad("argument kinds may name only note and doc")
			}
			if !slices.Contains(out.Kinds, s) {
				out.Kinds = append(out.Kinds, s)
			}
		}
		slices.Sort(out.Kinds)
	case Name, Title:
		pat := strings.TrimSpace(p.Pattern)
		if k == Name && pat == "" {
			return bad("argument pattern is required for a name Rule, such as q?-*")
		}
		if len(pat) > maxPattern {
			return bad("argument pattern is longer than " + strconv.Itoa(maxPattern) + " bytes")
		}
		if _, err := path.Match(pat, ""); err != nil {
			return bad("argument pattern is not a valid pattern: use * ? and [a-z] only")
		}
		out.Pattern = pat
	case Sources:
		out.Count = p.Count
		if out.Count == 0 {
			out.Count = 1
		}
		if out.Count < 1 || out.Count > maxSources {
			return bad("argument count must be between 1 and " + strconv.Itoa(maxSources))
		}
	case Headings:
		for _, h := range p.Headings {
			if h = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(h), "#")); h != "" && !slices.Contains(out.Headings, h) {
				out.Headings = append(out.Headings, h)
			}
		}
		if len(out.Headings) == 0 || len(out.Headings) > maxHeadings {
			return bad("argument headings must list 1 to " + strconv.Itoa(maxHeadings) + " heading texts")
		}
	case MaxSize:
		if p.Bytes < 1 {
			return bad("argument bytes is required for a max_size Rule: the largest text allowed, in bytes")
		}
		out.Bytes = p.Bytes
	case Contains, Excludes:
		if strings.TrimSpace(p.Text) == "" || len(p.Text) > maxText {
			return bad("argument text is required for a " + string(k) + " Rule, at most " + strconv.Itoa(maxText) + " bytes")
		}
		out.Text = p.Text
	case RefsResolve, NoDelete:
	case Required, Unique:
		for _, c := range p.Columns {
			if c = strings.TrimSpace(c); c != "" && !slices.Contains(out.Columns, c) {
				out.Columns = append(out.Columns, c)
			}
		}
		if len(out.Columns) == 0 || len(out.Columns) > maxColumns {
			return bad("argument columns must list 1 to " + strconv.Itoa(maxColumns) + " columns of the table")
		}
	case OneOf, Matches, Range:
		out.Column = strings.TrimSpace(p.Column)
		if out.Column == "" {
			return bad("argument column is required for a " + string(k) + " Rule: the column it checks")
		}
		switch k {
		case OneOf:
			for _, v := range p.Values {
				if !slices.Contains(out.Values, v) {
					out.Values = append(out.Values, v)
				}
			}
			if len(out.Values) == 0 || len(out.Values) > maxValues {
				return bad("argument values must list 1 to " + strconv.Itoa(maxValues) + " allowed values")
			}
		case Matches:
			pat := strings.TrimSpace(p.Pattern)
			if pat == "" || len(pat) > maxPattern {
				return bad("argument pattern is required for a matches Rule, such as *@*.* , at most " + strconv.Itoa(maxPattern) + " bytes")
			}
			if _, err := path.Match(pat, ""); err != nil {
				return bad("argument pattern is not a valid pattern: use * ? and [a-z] only")
			}
			out.Pattern = pat
		case Range:
			if p.Min == nil && p.Max == nil {
				return bad("argument min or max is required for a range Rule")
			}
			if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
				return bad("argument min is larger than max")
			}
			out.Min, out.Max = p.Min, p.Max
		}
	case Adders:
		for _, w := range p.Who {
			if w = strings.TrimPrefix(strings.TrimSpace(w), "@"); w != "" && !slices.Contains(out.Who, w) {
				out.Who = append(out.Who, w)
			}
		}
		if len(out.Who) == 0 {
			return bad("argument adders must name at least one bot or group")
		}
	case MaxRows:
		if p.Rows < 1 {
			return bad("argument rows is required for a max_rows Rule: the most rows the table may hold")
		}
		out.Rows = p.Rows
	default:
		return bad("argument kind is not a Rule kind")
	}
	return out, nil
}

// DefaultStatement is the statement of a Rule added without one, in the
// words a bot reads when the Rule stops it.
func DefaultStatement(k Kind, p Params) string {
	r := Rule{Kind: k, Params: p}
	switch k {
	case Accepts:
		return "Only " + plural(strings.Join(p.Kinds, " and ")) + " are filed here."
	case Sources:
		return "Anything filed here names at least " + count(p.Count, "source") + "."
	case RefsResolve:
		return "Every reference in a note here names something that exists."
	case Required, OneOf, Matches, Range, Unique, MaxRows:
		return "Rows here need: " + r.Requires() + "."
	case NoDelete:
		return "Rows here are never removed."
	case Adders:
		return "Only " + AddersNamed(p.Who) + " add to this queue; its takers and managers add too."
	}
	s := r.Requires()
	return "Notes here need: " + s + "."
}
