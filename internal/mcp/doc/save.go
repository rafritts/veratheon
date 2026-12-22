package doc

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

// dryRunLead heads every dry run, so the block cannot be mistaken for a
// change that happened.
const dryRunLead = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."

// change is one change to a doc, ready to be checked, stored and reported.
type change struct {
	op       string   // as did: names it
	changed  string   // the changed: line
	lead     string   // a sentence the bot must not miss, before the block
	newBytes bool     // the version brings bytes this doc did not have: look for identical docs
	noRules  string   // set for a change Rules are not checked on, saying why
	sources  []string // as sent; stored as lineage from the doc
	extra    answer.Checks
	// store puts the bytes in blob storage. It runs once the Rules have
	// passed and before the row is written (bytes first, row second), and
	// not at all for a dry run.
	store func(ctx context.Context) error
}

// apply checks the Rules on next, stores the bytes, writes the version and
// reports it. basedOn is the version next replaces; 0 makes a new doc.
func (s *session) apply(ctx context.Context, c change, next store.Doc, basedOn int) (answer.Answer, error) {
	tx := s.tx
	next.Author, next.Why = tx.Caller.ID, tx.Why
	from := lineage.Thing{Kind: "doc"}
	if basedOn > 0 {
		from.Key = strconv.FormatInt(next.ID, 10)
	}
	plan, err := lineage.MakePlan(ctx, tx.Conn, &refs.Resolver{Conn: tx.Conn, Readable: s.gate.Readable}, from, c.sources)
	if err != nil {
		return answer.Answer{}, err
	}
	v := verdict{none: c.noRules}
	if c.noRules == "" {
		if v, err = s.check(ctx, next, plan.Total()); err != nil {
			return answer.Answer{}, err
		}
		if v.stops() {
			return v.refusal(s, next.Path), nil
		}
	}
	if c.store != nil && !tx.DryRun {
		if err := c.store(ctx); err != nil {
			return answer.Answer{}, err
		}
	}
	var saved store.Doc
	if basedOn == 0 {
		saved, err = store.CreateDoc(ctx, tx.Conn, next, tx.Now)
	} else {
		saved, err = store.SaveDoc(ctx, tx.Conn, next, basedOn, tx.Now)
	}
	if err != nil {
		return answer.Answer{}, err
	}
	if err := v.record(ctx, s, c.op, saved); err != nil {
		return answer.Answer{}, err
	}
	added := 0
	if len(plan.Sources) > 0 {
		from.Key = strconv.FormatInt(saved.ID, 10)
		if added, err = lineage.Apply(ctx, tx.Conn, plan, from, saved.Version, tx.Caller.ID, tx.Now); err != nil {
			return answer.Answer{}, err
		}
	}
	return s.report(ctx, c, saved, v, sourcesFinding(plan, added))
}

// report is the answer to a change: the status block, every line filled.
func (s *session) report(ctx context.Context, c change, d store.Doc, v verdict, sources string) (answer.Answer, error) {
	tx := s.tx
	s.saved = &d
	tx.Count(obs.Counts{RowsChanged: 1, Bytes: d.Size})
	pl, err := locate.Path(ctx, tx, s.people, d.Path)
	if err != nil {
		return answer.Answer{}, err
	}
	recent, err := s.recent(ctx, d)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("Rules", v.finding(tx.DryRun))
	if c.newBytes {
		same, err := s.identical(ctx, d)
		if err != nil {
			return answer.Answer{}, err
		}
		checks.Add("identical doc", same)
		checks.Add("text", textFinding(d))
	}
	checks = append(checks, c.extra...)
	checks.Add("sources", sources)
	st := &answer.Status{
		Did:     fmt.Sprintf("doc %s  %s  (version %d)", c.op, d.Path, d.Version),
		Where:   pl.String(),
		Changed: c.changed,
		Checked: checks,
		Recent:  recent,
	}
	undo := s.undoCall(d)
	st.Undo = &undo
	a := answer.Answer{Status: st, Body: joinLines(c.lead, v.lead(tx.DryRun))}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = joinLines(dryRunLead, a.Body)
	}
	if !d.Removed {
		a.Next = append(a.Next, answer.C("doc", "status", "path", d.Path, "since", itoa(d.Version)))
		if d.Description == "" {
			a.Next = append(a.Next, answer.C("doc", "describe", "path", d.Path, "description", "…"))
		}
	}
	a.Next = append(a.Next, answer.LookAt(itempath.FolderOf(d.Path)))
	return a, nil
}

// undoCall takes back a change the caller just made: doc op=undo after
// every change, which takes back a creation by removing the doc while
// nobody has built on it. One shape, so a bot never wonders why it varies.
func (s *session) undoCall(d store.Doc) answer.Call {
	return answer.C("doc", "undo", "path", d.Path)
}

// identical names the other live docs with the same bytes that the caller
// may read: "an identical doc already filed elsewhere".
func (s *session) identical(ctx context.Context, d store.Doc) (string, error) {
	same, err := store.DocsWithHash(ctx, s.tx.Conn, d.SHA256)
	if err != nil {
		return "", err
	}
	var seen []string
	for _, o := range same {
		if o.ID == d.ID {
			continue
		}
		ok, err := s.gate.Readable(o.Path)
		if err != nil {
			return "", err
		}
		if ok {
			seen = append(seen, fmt.Sprintf("%s (version %d, by %s)", o.Path, o.Version, s.who(o.Author)))
		}
	}
	switch {
	case len(seen) == 0:
		return "none elsewhere that you can read", nil
	case len(seen) > 3:
		return fmt.Sprintf("the same bytes are also filed at %s and %d more", strings.Join(seen[:3], ", "), len(seen)-3), nil
	}
	return "the same bytes are also filed at " + strings.Join(seen, ", "), nil
}

// textFinding is what the checked: line says about the text.
func textFinding(d store.Doc) string {
	if !d.HasText {
		return "not extracted (" + d.TextNote + ")"
	}
	s := "extracted, " + answer.Size(len(d.Text))
	if p := pageCount(d.Text); p > 0 {
		s += ", " + answer.Count(p, "page")
	}
	if d.TextNote != "" {
		s += "; " + d.TextNote
	}
	return s
}

func sourcesFinding(p lineage.Plan, added int) string {
	total := p.Stored + added
	s := "none declared"
	if total > 0 {
		s = itoa(total) + " declared"
	}
	if added > 0 && added < total {
		s += " (" + itoa(added) + " added by this change)"
	}
	var text []string
	for _, src := range p.Sources {
		if src.AsText != "" {
			text = append(text, src.AsText)
		}
	}
	if len(text) > 0 {
		s += " · kept as plain text: " + strings.Join(text[:min(len(text), 2)], "; ")
	}
	if p.Self > 0 {
		s += " · a doc is not its own source; " + answer.Count(p.Self, "source") + " dropped"
	}
	return s
}
