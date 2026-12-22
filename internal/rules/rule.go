// Package rules is the Rule: what must be true of what is stored in a
// folder, a table or an area (ARCHITECTURE.md "The three words" and
// section 3, VERATHEON_APP.md "Rules and declarations").
//
// A Rule is one of a small, closed set of kinds, each checked by plain
// deterministic code over what is about to be stored: no code from a bot,
// no model. If the service cannot check it, it is a Convention, not a
// Rule. The checker is pure; storage of v_rules and v_declarations lives
// beside it.
package rules

import (
	"slices"
	"strings"
	"time"
)

// Kind is what a Rule requires.
type Kind string

// The closed set. Each is checked from the item alone.
const (
	Accepts     Kind = "accepts"      // which kinds of item the place takes: note, doc
	Name        Kind = "name"         // the item's name (last path segment) matches a pattern
	Title       Kind = "title"        // the item has a title, matching a pattern if one is set
	Sources     Kind = "sources"      // a write names at least N sources
	Headings    Kind = "headings"     // the text has each of these headings
	MaxSize     Kind = "max_size"     // the text is at most N bytes
	Contains    Kind = "contains"     // the text contains a phrase
	Excludes    Kind = "excludes"     // the text does not contain a phrase
	RefsResolve Kind = "refs_resolve" // every @ and # reference in the text names something that exists

	// The kinds a table takes, checked against the rows a write changes.
	Required Kind = "required"  // these columns are never NULL or blank
	OneOf    Kind = "one_of"    // a column's value is one of a set
	Matches  Kind = "matches"   // a column's value matches a pattern
	Range    Kind = "range"     // a column's value is a number from min to max
	Unique   Kind = "unique"    // no two rows share the values of these columns
	NoDelete Kind = "no_delete" // rows may be added and changed but never removed
	MaxRows  Kind = "max_rows"  // the table holds at most this many rows

	// Adders goes on one queue's folder (queues/<name>/) and says who may
	// add to it. It is about who adds, not what an item holds, so Check
	// passes over it: the queue verb applies it, and it is never broken on
	// purpose. queue op=create and op=change adders= make and change it.
	Adders Kind = "adders"
)

// Kinds is every kind, in the order help lists them.
var Kinds = []Kind{Accepts, Name, Title, Sources, Headings, MaxSize, Contains, Excludes, RefsResolve,
	Required, OneOf, Matches, Range, Unique, NoDelete, MaxRows}

// TableKinds are the kinds that go on a table, and only on a table.
var TableKinds = []Kind{Required, OneOf, Matches, Range, Unique, NoDelete, MaxRows}

// ForTable reports whether a kind checks the rows of a table.
func (k Kind) ForTable() bool { return slices.Contains(TableKinds, k) }

// ItemKinds are the kinds of item an accepts Rule can name.
var ItemKinds = []string{"note", "doc"}

// OnKind is what a Rule is attached to.
type OnKind string

const (
	OnFolder OnKind = "folder"
	OnTable  OnKind = "table"
	OnArea   OnKind = "area"
)

// On is the folder, table or area a Rule is attached to.
type On struct {
	Kind OnKind
	Name string // a folder ends in "/"
}

// String is how a bot reads it: "folder finance/reports/", "area finance".
func (o On) String() string { return string(o.Kind) + " " + o.Name }

// Params are a Rule's parameters. Each kind reads only its own.
type Params struct {
	Kinds    []string `json:"kinds,omitempty"`    // accepts
	Pattern  string   `json:"pattern,omitempty"`  // name, title
	Count    int      `json:"count,omitempty"`    // sources
	Headings []string `json:"headings,omitempty"` // headings
	Bytes    int      `json:"bytes,omitempty"`    // max_size
	Text     string   `json:"text,omitempty"`     // contains, excludes
	Column   string   `json:"column,omitempty"`   // one_of, matches, range
	Columns  []string `json:"columns,omitempty"`  // required, unique
	Values   []string `json:"values,omitempty"`   // one_of
	Min      *float64 `json:"min,omitempty"`      // range
	Max      *float64 `json:"max,omitempty"`      // range
	Rows     int      `json:"rows,omitempty"`     // max_rows
	Who      []string `json:"who,omitempty"`      // adders: bot and group names, without @
}

// Rule is one row of v_rules.
type Rule struct {
	ID        int64
	On        On
	Kind      Kind
	Params    Params
	Statement string // the librarian's own words
	MadeBy    string // principal id
	MadeAt    time.Time
	RemovedBy string
	RemovedAt time.Time // zero while in force
}

// InForce reports whether the Rule has not been removed.
func (r Rule) InForce() bool { return r.RemovedAt.IsZero() }

// Requires says in a few words what the Rule checks, from its kind and
// parameters: "at least 1 source", "name matches q?-*".
func (r Rule) Requires() string {
	p := r.Params
	switch r.Kind {
	case Accepts:
		return "only " + plural(strings.Join(p.Kinds, " or ")) + " here"
	case Name:
		return "name matches " + p.Pattern
	case Title:
		if p.Pattern == "" {
			return "a title"
		}
		return "title matches " + p.Pattern
	case Sources:
		return "at least " + count(p.Count, "source")
	case Headings:
		return "headings " + quoteAll(p.Headings)
	case MaxSize:
		return "at most " + itoa(p.Bytes) + " bytes"
	case Contains:
		return "the text contains " + quote(p.Text)
	case Excludes:
		return "the text does not contain " + quote(p.Text)
	case RefsResolve:
		return "every reference names something that exists"
	case Required:
		return strings.Join(p.Columns, ", ") + " never empty"
	case OneOf:
		return p.Column + " one of " + quoteAll(p.Values)
	case Matches:
		return p.Column + " matches " + p.Pattern
	case Range:
		return p.Column + " " + rangeText(p.Min, p.Max)
	case Unique:
		return strings.Join(p.Columns, ", ") + " unique"
	case NoDelete:
		return "rows are never removed"
	case MaxRows:
		return "at most " + itoa(p.Rows) + " rows"
	case Adders:
		return "only " + AddersNamed(p.Who) + " add, with the queue's takers and managers"
	}
	return string(r.Kind)
}

func plural(kinds string) string {
	return strings.ReplaceAll(strings.ReplaceAll(kinds, "note", "notes"), "doc", "docs")
}

func rangeText(min, max *float64) string {
	switch {
	case min != nil && max != nil:
		return "from " + num(*min) + " to " + num(*max)
	case min != nil:
		return "at least " + num(*min)
	}
	return "at most " + num(*max)
}

// AddersNamed is an adders Rule's names as a bot reads them: "@sweeper,
// @cleaners".
func AddersNamed(who []string) string {
	parts := make([]string, len(who))
	for i, w := range who {
		parts[i] = "@" + w
	}
	return strings.Join(parts, ", ")
}
