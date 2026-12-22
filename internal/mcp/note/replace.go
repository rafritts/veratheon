package note

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// replace is write mode=replace on an existing note (see "Concurrent
// writers"): straight through when based_on is current; otherwise the
// change is carried across the versions made since, unless it collides.
func replace(ctx context.Context, s *session, cur store.Note, w writeArgs) (answer.Answer, error) {
	tx, people := s.tx, s.people
	if w.basedOn > cur.Version {
		return badVersion(cur.Path, w.basedOn, cur.Version), nil
	}
	next := cur
	next.Body = w.body
	if w.titleSent {
		next.Title = w.title
	}
	if w.basedOn == cur.Version {
		prefix := "replaced the text · "
		if w.own {
			prefix = fmt.Sprintf("replaced version %d, which you wrote, so no based_on was needed · ", cur.Version)
		}
		return s.saveVersion(ctx, "write", store.EventWrite, cur, next, prefix, w.sources)
	}

	base, err := store.NoteVersion(ctx, tx.Conn, cur.ID, w.basedOn)
	if err != nil {
		return answer.Answer{}, err
	}
	since, err := sinceText(ctx, tx, people, cur.ID, w.basedOn)
	if err != nil {
		return answer.Answer{}, err
	}
	merged, hits := merge3(rawLines(base.Body), rawLines(cur.Body), rawLines(w.body))
	titleClash := w.titleSent && w.title != base.Title && cur.Title != base.Title && w.title != cur.Title
	if len(hits) > 0 || titleClash {
		return collided(tx, people, cur, w.basedOn, since, hits, titleClash), nil
	}
	next.Body = strings.Join(merged, "\n")
	if !w.titleSent || w.title == base.Title {
		next.Title = cur.Title
	}
	prefix := fmt.Sprintf("carried across: your change was based on version %d; %s changed other lines, so both are kept · ", w.basedOn, since)
	return s.saveVersion(ctx, "write", store.EventWrite, cur, next, prefix, w.sources)
}

// sinceText names the versions made after basedOn, as a clause ending in
// a comma: "version 6 by sales-bot, 2 minutes ago," or "versions 6–8 by
// sales-bot and you, the latest just now,".
func sinceText(ctx context.Context, tx *workspace.Tx, people *roster.People, noteID int64, basedOn int) (string, error) {
	vs, err := store.NoteVersions(ctx, tx.Conn, noteID, basedOn, 1000)
	if err != nil || len(vs) == 0 {
		return "", err
	}
	who := map[string]bool{}
	for _, v := range vs {
		who[people.Who(tx, v.Author)] = true
	}
	last := vs[len(vs)-1]
	if len(vs) == 1 {
		return fmt.Sprintf("version %d by %s, %s,", last.Version, joinNames(who), answer.Ago(tx.Now, last.CreatedAt)), nil
	}
	return fmt.Sprintf("versions %d–%d by %s, the latest %s,", vs[0].Version, last.Version, joinNames(who), answer.Ago(tx.Now, last.CreatedAt)), nil
}

const (
	maxHitsShown     = 3
	maxHitLinesShown = 6
)

// collided refuses a replace whose change overlaps one made since, with
// the current version, who made it, when, and the passages in question.
func collided(tx *workspace.Tx, people *roster.People, cur store.Note, basedOn int, since string, hits []collision, title bool) answer.Answer {
	why := fmt.Sprintf("Your change was based on version %d, but the note is now at version %d: %s changed the same lines you did. Nothing was changed.",
		basedOn, cur.Version, since)
	var b strings.Builder
	if title {
		b.WriteString("the title collides too: both changed it differently\n")
	}
	for i, h := range hits {
		if i == maxHitsShown {
			fmt.Fprintf(&b, "%d more colliding passages not shown\n", len(hits)-maxHitsShown)
			break
		}
		fmt.Fprintf(&b, "collision %d (version %d, %s):\n", i+1, basedOn, spanText(h.BaseFrom, h.BaseTo))
		writeSide(&b, fmt.Sprintf("  version %d has:", cur.Version), h.Theirs)
		writeSide(&b, "  yours has:", h.Mine)
	}
	fix := answer.C("note", "read", "path", cur.Path)
	return answer.Answer{
		Refusal: &answer.Refusal{Code: obs.Conflict, Why: why, Fix: &fix},
		Body:    strings.TrimRight(b.String(), "\n"),
		Next: []answer.Call{
			answer.C("note", "read", "path", cur.Path),
			answer.C("note", "read", "path", cur.Path, "version", itoa(basedOn)),
		},
	}
}

func spanText(from, to int) string {
	switch {
	case to == from:
		return fmt.Sprintf("after line %d", from)
	case to == from+1:
		return fmt.Sprintf("line %d", from+1)
	}
	return fmt.Sprintf("lines %d–%d", from+1, to)
}

func writeSide(b *strings.Builder, label string, lines []string) {
	b.WriteString(label)
	if len(lines) == 0 {
		b.WriteString(" (nothing: the lines are removed)\n")
		return
	}
	b.WriteByte('\n')
	for i, l := range lines {
		if i == maxHitLinesShown {
			fmt.Fprintf(b, "    … %d more lines\n", len(lines)-maxHitLinesShown)
			break
		}
		b.WriteString("    | ")
		b.WriteString(answer.Clip(l, 120))
		b.WriteByte('\n')
	}
}
