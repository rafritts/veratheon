package note

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/lineage"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// change is one change to a note, ready to be checked, stored and reported.
type change struct {
	op      string      // the op, as did: names it
	before  *store.Note // nil when the change creates the note
	changed string      // the changed: line
	lead    string      // a sentence the bot must not miss, put before the block
	extra   answer.Checks
	added   int // sources this change stored that the note did not have
}

// dryRunLead heads every dry run, so the block cannot be mistaken for a
// change that happened.
const dryRunLead = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."

// commit checks the Rules that apply to what is about to be stored. A
// broken Rule the caller did not declare refuses the change, and nothing
// is stored. Otherwise save stores it, any declaration is recorded with
// the version it made, and the change is reported.
func (s *session) commit(ctx context.Context, c change, p proposal, save func(next store.Note) (store.Note, error)) (answer.Answer, error) {
	v, err := s.check(ctx, p)
	if err != nil {
		return answer.Answer{}, err
	}
	if v.stops() {
		s.exists = p.next.ID != 0
		return v.refusal(s, p.next.Path)
	}
	saved, err := save(p.next)
	if err != nil {
		return answer.Answer{}, err
	}
	if err := v.record(ctx, s, c.op, saved); err != nil {
		return answer.Answer{}, err
	}
	if err := s.recordConvention(ctx, c.before, saved); err != nil {
		return answer.Answer{}, err
	}
	if err := s.keep(ctx, &c, p, saved); err != nil {
		return answer.Answer{}, err
	}
	return c.report(ctx, s, saved, p, v)
}

// report builds the answer to a change: the status block, unasked, with
// every line filled in.
func (c change) report(ctx context.Context, s *session, after store.Note, p proposal, v verdict) (answer.Answer, error) {
	tx := s.tx
	s.saved = &after
	tx.Count(obs.Counts{RowsChanged: 1, Bytes: int64(len(after.Body))})
	pl, err := locate.Path(ctx, tx, s.people, after.Path)
	if err != nil {
		return answer.Answer{}, err
	}
	recent, err := Recent(ctx, tx, s.people, after.ID, after.Version)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("Rules", v.finding(tx.DryRun))
	// A removed note's own references are not read by anyone, so they go
	// unchecked; what refers to it is the finding that matters.
	if !after.Removed {
		found, err := storedRefsFinding(ctx, s, after, p.found, p.skipped)
		if err != nil {
			return answer.Answer{}, err
		}
		checks.Add("references", found)
	}
	checks = append(checks, c.extra...)
	if e := edgesFinding(s.sent); e != "" {
		checks.Add("text", e)
	}
	checks.Add("sources", sourcesFinding(p.sources, c.added))
	st := &answer.Status{
		Did:     fmt.Sprintf("note %s  %s  (version %d)", c.op, after.Path, after.Version),
		Where:   pl.String(),
		Changed: c.changed,
		Checked: checks,
		Recent:  recent,
	}
	undo := s.undoCall(after)
	st.Undo = &undo
	a := answer.Answer{Status: st, Body: joinLines(c.lead, v.lead(tx.DryRun))}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = joinLines(dryRunLead, a.Body)
	}
	if !after.Removed {
		a.Next = append(a.Next, answer.C("note", "status", "path", after.Path, "since", itoa(after.Version)))
	}
	a.Next = append(a.Next, answer.LookAt(itempath.FolderOf(after.Path)))
	for _, t := range p.found {
		if t.What == refs.Missing && len(t.Nearest) > 0 {
			a.Next = append(a.Next, answer.C("look", "resolve", "ref", t.Nearest[0]))
			break
		}
	}
	return a, nil
}

// undoCall is the call that takes back a change the caller just made. It
// is the same shape after every change, a creation included: note op=undo
// takes back a creation by removing the note, while nobody else has
// changed it. A bot offered two shapes (op=remove after a create) was
// left guessing why they differed.
func (s *session) undoCall(after store.Note) answer.Call {
	return answer.C("note", "undo", "path", after.Path)
}

// edgesFinding says, for a body that begins or ends with blank lines, that
// they were kept: a body is stored exactly as sent, and a bot that sent
// them by accident should not have to read the note back to find out.
func edgesFinding(body string) string {
	lines := strings.Split(body, "\n")
	lead, trail := 0, 0
	for lead < len(lines) && strings.TrimSpace(lines[lead]) == "" {
		lead++
	}
	if lead == len(lines) {
		return ""
	}
	for i := len(lines) - 1; i > 0 && strings.TrimSpace(lines[i]) == ""; i-- {
		trail++
	}
	// One newline at the very end is how text ends, not a blank line.
	if trail > 0 && lines[len(lines)-1] == "" {
		trail--
	}
	var kept []string
	if lead > 0 {
		kept = append(kept, answer.Count(lead, "leading blank line"))
	}
	if trail > 0 {
		kept = append(kept, answer.Count(trail, "trailing blank line"))
	}
	if len(kept) == 0 {
		return ""
	}
	return "stored exactly as sent, with its " + strings.Join(kept, " and ")
}

// sourcesFinding is what the checked: line says about lineage: how many
// sources the note has declared now, so a note with none says so every
// time it changes ("none declared" is the nudge, not an error).
func sourcesFinding(p lineage.Plan, added int) string {
	total := p.Stored + added
	var s string
	switch total {
	case 0:
		s = "none declared"
	default:
		s = itoa(total) + " declared"
	}
	if added > 0 && added < total {
		s += " (" + itoa(added) + " added by this change)"
	}
	if have := len(p.Sources) - added; have > 0 && total > 0 {
		s += " · already declared before: " + itoa(have)
	}
	if r := resolvedSources(p.Sources); r != "" {
		s += " · " + r
	}
	if p.Self > 0 {
		s += " · a note is not its own source; " + answer.Count(p.Self, "source") + " dropped"
	}
	return s
}

// sourcesListed is the most sources a receipt says the resolution of.
const sourcesListed = 4

// sourceKinds names what a source was taken to be.
var sourceKinds = map[string]string{"note": "note", "doc": "doc", "table": "table", "row": "row", "issue": "issue",
	"queue": "queue", "item": "queue item", "pointer": "pointer"}

// resolvedSources says what each source sent was taken to be, and how to
// link one kept as text. A bot sent sources=["the Acme row
// in sales_metro_businesses"], was told "1 declared", and believed it had
// linked the row.
func resolvedSources(sources []lineage.Source) string {
	var parts []string
	text := false
	for k, src := range sources {
		if k == sourcesListed {
			parts = append(parts, "and "+answer.Count(len(sources)-k, "more"))
			break
		}
		if src.Thing.Kind != "text" {
			parts = append(parts, src.Sent+" → "+sourceKinds[src.Thing.Kind])
			continue
		}
		text = true
		w := strconv.Quote(answer.Clip(src.Sent, 60)) + " → kept as text"
		if src.AsText != "" {
			w += " (" + src.AsText + ")"
		}
		parts = append(parts, w)
	}
	if len(parts) == 0 {
		return ""
	}
	s := strings.Join(parts, ", ")
	if text {
		s += "; to link one, write a note's path, #<table>/<row> or #queues/<queue>/<n>, as find prints them"
	}
	return s
}

func joinLines(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "\n" + b
}

// recordConvention keeps a change to a note under library/ as a change of
// structure, for watch op=structure and op=digest: the Conventions are how
// the workspace is run. A note moved in or out counts on the library/ side.
func (s *session) recordConvention(ctx context.Context, before *store.Note, after store.Note) error {
	in := func(n *store.Note) bool {
		return n != nil && !n.Removed && strings.HasPrefix(n.Path, ConventionsFolder)
	}
	if !in(before) && !in(&after) {
		return nil
	}
	value := func(n *store.Note) string {
		if !in(n) {
			return ""
		}
		return n.Path + " v" + itoa(n.Version)
	}
	target := after.Path
	if !in(&after) {
		target = before.Path
	}
	return store.RecordStructureChange(ctx, s.tx.Conn, store.StructureChange{At: s.tx.Now, PrincipalID: s.tx.Caller.ID,
		Kind: store.StructConvention, Target: target, Before: value(before), After: value(&after), RequestID: s.tx.RequestID})
}

// ConventionsFolder is where the workspace's Conventions are kept.
const ConventionsFolder = "library/"
