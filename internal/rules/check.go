package rules

import (
	"strings"
)

// Item is what is about to be stored, as the checker needs it. The caller
// works out the headings and resolves the references, so the checker
// stays pure.
type Item struct {
	Kind     string // note, doc
	Path     string
	Title    string
	Body     string
	Headings []string // heading texts, outside code
	// Sources is how many sources the item will have declared once the
	// change is stored: those already stored and those this change adds.
	Sources int
	Refs    []Ref
}

// Ref is one distinct reference in the text and whether it resolves.
type Ref struct {
	Text    string // as written: "#finance/q3"
	Exists  bool
	Nearest string // the closest existing name, "" when none
}

// State is the outcome of one Rule for one item.
type State int

const (
	Holds State = iota + 1
	Broken
)

// Fix says what would satisfy a broken Rule: in words, and as the argument
// of a write to change, so a verb can print the call.
type Fix struct {
	Text  string // one sentence a bot can act on
	Arg   string // FixPath, FixTitle, FixBody, FixSources, or "" when no argument helps
	Value string // a placeholder for the argument, such as "<what this was made from>"
}

// What a Fix changes.
const (
	FixPath    = "path"
	FixTitle   = "title"
	FixBody    = "body"
	FixSources = "sources"
)

// Result is one Rule checked against one item.
type Result struct {
	Rule  Rule
	State State
	Wrong string // for a broken Rule: what exactly is wrong, one sentence
	Fix   Fix
}

// Area is an area as the checker needs it.
type Area struct {
	Name   string
	Folder string // ends in "/"
}

// Applies reports whether a Rule covers an item at path: attached to the
// folder it sits in or any folder above, or to an area whose folder holds
// it. Table Rules cover no item.
func Applies(r Rule, path string, areas []Area) bool {
	switch r.On.Kind {
	case OnFolder:
		return strings.HasPrefix(path, r.On.Name)
	case OnArea:
		for _, a := range areas {
			if a.Name == r.On.Name {
				return strings.HasPrefix(path, a.Folder)
			}
		}
	}
	return false
}

// Check returns, in the order given, each Rule that applies to the item
// and whether it holds.
func Check(rs []Rule, areas []Area, it Item) []Result {
	var out []Result
	for _, r := range rs {
		if !r.InForce() || r.Kind == Adders || !Applies(r, it.Path, areas) {
			continue
		}
		out = append(out, checkOne(r, it))
	}
	return out
}

// BrokenOnes returns the results that are broken.
func BrokenOnes(rs []Result) []Result {
	var out []Result
	for _, r := range rs {
		if r.State == Broken {
			out = append(out, r)
		}
	}
	return out
}
