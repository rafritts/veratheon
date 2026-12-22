package issue

import (
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Matches is what an open found the new issue may repeat, as the Data of
// its answer: the title matches of a likely_duplicate refusal, and the
// issues citing the same, on that refusal or on an issue opened beside
// them. Title, Status and Shared are as they were at the open.
type Matches struct {
	Likely []Match `json:",omitempty"`
	Citing []Match `json:",omitempty"`
}

// Opened is the Data of an open that was carried out: the new issue's
// number, and the issues citing the same that it was opened beside.
type Opened struct {
	Number int64
	Matches
}

// Match is one active issue an open matched.
type Match struct {
	Number        int64
	Title, Status string
	Shared        []string `json:",omitempty"` // the new title's significant words it holds
	All           bool     `json:",omitempty"` // it holds every one
	Cites         []string `json:",omitempty"` // the references both cite, as the new issue writes them
}

func matches(likely []Likely, citing []Citing) Matches {
	var m Matches
	for _, l := range likely {
		m.Likely = append(m.Likely, Match{Number: l.Issue.ID, Title: l.Issue.Title, Status: l.Issue.Status, Shared: l.Shared, All: l.All})
	}
	for _, c := range citing {
		m.Citing = append(m.Citing, Match{Number: c.Issue.ID, Title: c.Issue.Title, Status: c.Issue.Status, Cites: c.Refs})
	}
	return m
}

// duplicateRefusal stops an open whose title may repeat an active issue's:
// it names the issues and what each shares, any that cite what this one
// cites as well, and the two ways on, a comment there or the same call
// with duplicate_ok=true. likely is never empty. Its Data is the matches.
func duplicateRefusal(in Opening, likely []Likely, citing []Citing) (answer.Answer, error) {
	again := answer.C("issue", "open", "title", in.Title, "duplicate_ok", "true")
	if in.Body != "" {
		again.Args = append(again.Args, answer.Arg{Name: "body", Value: "…"})
	}
	r := &answer.Refusal{Code: obs.LikelyDuplicate, Fix: &again}
	first := likely[0].Issue.ID
	if likely[0].All {
		r.Missing = fmt.Sprintf("%s holds every significant word: %s", Ref(first), strings.Join(likely[0].Shared, ", "))
	} else {
		r.Why = dupWhy
		r.Missing = fmt.Sprintf("%s holds most of this title: %s", Ref(first), strings.Join(likely[0].Shared, ", "))
	}
	var b strings.Builder
	b.WriteString("It may repeat:")
	for _, l := range likely {
		fmt.Fprintf(&b, "\n  %-11s %-11s %s · shares %s", Ref(l.Issue.ID), Words(l.Issue.Status), quoteTitle(l.Issue.Title, 60), strings.Join(l.Shared, ", "))
	}
	citeLines(&b, citing)
	if bare := bareInTitle(in.Title); bare != "" {
		b.WriteString("\nIn the title, " + bare + ".")
	}
	return answer.Answer{Refusal: r, Body: b.String(),
		Next: []answer.Call{answer.C("issue", "read", "id", ID(first)), answer.C("issue", "comment", "id", ID(first), "body", "…")}}.WithData(matches(likely, citing))
}

// dupWhy is the refusal's sentence when no active issue holds every word
// of the title (the standard sentence for the code says that one does).
const dupWhy = "This may repeat an active issue, so nothing was opened. If it does, add to that issue with a comment; if this one is different, send the same call again with duplicate_ok=true."

// citeWarning is the body of an open that cites what active issues cite:
// it was opened, and may still repeat one of them.
func citeWarning(id int64, citing []Citing) string {
	var b strings.Builder
	b.WriteString("Opened, but it may repeat an active issue that cites the same:")
	citeLines(&b, citing)
	closeIt := answer.C("issue", "close", "id", ID(id), "as", duplicate, "of", ID(citing[0].Issue.ID), "note", "duplicate of "+Ref(citing[0].Issue.ID))
	b.WriteString("\nIf it does: " + closeIt.String())
	return b.String()
}

func citeLines(b *strings.Builder, citing []Citing) {
	for _, c := range citing {
		fmt.Fprintf(b, "\n  %-11s %-11s %s · also cites %s", Ref(c.Issue.ID), Words(c.Issue.Status), quoteTitle(c.Issue.Title, 60), cited(c))
	}
}

// dupFinding is the checked: line of an open: none, the title matches it
// was opened beside with duplicate_ok=true, and the issues citing the same
// that the body lists.
func dupFinding(likely []Likely, citing []Citing) string {
	var parts []string
	if len(likely) > 0 {
		var ids []string
		for _, l := range likely {
			ids = append(ids, Ref(l.Issue.ID))
		}
		parts = append(parts, strings.Join(ids, ", ")+", opened anyway (duplicate_ok)")
	}
	if len(citing) > 0 {
		var ids []string
		for _, c := range citing {
			ids = append(ids, Ref(c.Issue.ID))
		}
		parts = append(parts, strings.Join(ids, ", ")+" cite the same, listed above")
	}
	if len(parts) == 0 {
		return "none among active issues"
	}
	return strings.Join(parts, "; ")
}
