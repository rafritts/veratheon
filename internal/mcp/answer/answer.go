// Package answer is the shape of everything a verb says back to a bot.
//
// Every verb returns an Answer and nothing else. That is what makes these
// hold across the whole surface without each verb having to remember them:
//
//   - the summary comes first and is short;
//   - a change always ends with the status block, and its checked: line is
//     never empty, because silence must not be read as "fine";
//   - a refusal always carries the call that would work;
//   - every answer ends with next:, up to five calls: those that can be
//     sent as they are on next:, and shapes holding a … to replace on
//     fill in:;
//   - the same answer is always the same text.
//
// See VERATHEON_APP.md section 5: "Every answer offers the next moves", "The
// status block" and "Spending no tokens".
package answer

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// MaxNext is the most calls a next: line offers.
const MaxNext = 5

// Answer is what one call returns.
type Answer struct {
	// Body is what was asked for: the note, the rows, the listing. Summary
	// first, at most about a screen. Lists are capped by the verb, which
	// says how many more there are and how to get them.
	Body string

	// Status is set by every call that changed something, and by no other.
	Status *Status

	// Where and Recent are for reads. A change carries them in Status.
	Where  string
	Recent string

	// Stale is set when the store could not be reached and the answer came
	// from this machine's last copy.
	Stale bool

	// Refusal is set when the call was not carried out.
	Refusal *Refusal

	// Next is what makes sense from here. Only calls the caller's Grants
	// allow belong in it. After a write, reading the same thing back is
	// never among them: the status block already said what changed.
	Next []Call

	// Again says nothing was done yet and asking again later may find
	// something: a take that found nothing waiting. A door running work
	// that may wait (verb.Work.Wait) asks again. It is never shown, and
	// never kept with a stored answer.
	Again *Again `json:"-"`

	// Data is the op's facts for a door that is not text, such as the
	// human API: the keys and facts it shows a page around the answer.
	// Render never shows it, so a bot reads the same bytes with or
	// without it. It is kept with a stored answer, so a replay hands a
	// door the same facts as the first run. It is content: it never goes
	// to logs or metrics. Only ops a door other than MCP drives set it,
	// with WithData.
	Data json.RawMessage `json:",omitempty"`

	// Replayed says the answer came from the log: the request id already
	// answered this call, and nothing ran now.
	Replayed bool `json:"-"`
}

// WithData returns a with v as its Data. v must come out the same on a
// re-run of the write, since a replay hands back what the first run kept.
func (a Answer) WithData(v any) (Answer, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return a, obs.E(obs.Internal, "encode answer data", err)
	}
	a.Data = b
	return a, nil
}

// DataOf is a's Data as a T; false when a carries none.
func DataOf[T any](a Answer) (T, bool, error) {
	var v T
	if len(a.Data) == 0 {
		return v, false, nil
	}
	if err := json.Unmarshal(a.Data, &v); err != nil {
		return v, false, obs.E(obs.Internal, "decode answer data", err)
	}
	return v, true, nil
}

// Again is when to ask again.
type Again struct {
	// At is the soonest moment something is known to come free (a lease
	// ending, a later item coming ready); zero when none is known.
	At time.Time
}

// Refused reports whether the call was not carried out.
func (a Answer) Refused() bool { return a.Refusal != nil }

// Code is the outcome code of the answer, for the audit trail.
func (a Answer) Code() obs.Code {
	if a.Refusal != nil {
		return a.Refusal.Code
	}
	return obs.OK
}

// Render is the text a bot reads.
func (a Answer) Render() string {
	var b strings.Builder
	section := func(s string) {
		s = strings.TrimRight(s, "\n")
		if s == "" {
			return
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(s)
	}

	if a.Stale {
		section("may be out of date: storage could not be reached, so this is the last copy this machine has.")
	}
	if a.Refusal != nil {
		section(a.Refusal.render())
	}
	section(a.Body)

	next := a.Next
	if len(next) > MaxNext {
		next = next[:MaxNext]
	}
	switch {
	case a.Status != nil:
		section(a.Status.render(next))
	default:
		var tail []string
		if a.Where != "" {
			tail = append(tail, "where:  "+a.Where)
		}
		if a.Recent != "" {
			tail = append(tail, "recent: "+a.Recent)
		}
		ready, shapes := splitCalls(next)
		if len(ready) > 0 {
			tail = append(tail, "next:   "+joinCalls(ready))
		}
		if len(shapes) > 0 {
			tail = append(tail, "fill in: "+joinCalls(shapes)+fillHint)
		}
		section(strings.Join(tail, "\n"))
	}
	return b.String()
}
