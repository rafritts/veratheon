package issue

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// plateShown is the most issues the plate's "since you last looked" (or
// "new to you") lists.
const plateShown = 5

// Plate is the briefing's block on issues: what is assigned to the bot or
// its groups, the issues that concern it where someone else acted after it
// last read or acted on them, and how many are active and how many of those
// wait for anyone. It is "" for a caller that may not read issues, or when
// there is nothing to say. Calls
// are the next calls it suggests, first first.
//
// "Last read" comes from the trail, which keeps calls in detail for
// LogKept and receives a read with the next write; an issue read so long
// ago that the trail no longer holds it shows as new again.
func Plate(ctx context.Context, conn *sql.Conn, who workspace.Caller, now time.Time) (string, []answer.Call, error) {
	gw := grants.Who{ID: who.ID, Name: who.Name, Kind: who.Kind, Rank: who.Rank, Groups: who.Groups}
	if ok, err := MayRead(ctx, conn, who); err != nil || !ok || who.ID == "" {
		return "", nil, err
	}
	mine := store.IssueFilter{Principal: who.ID, Groups: who.Groups}
	counts, err := store.IssueCounts(ctx, conn, mine)
	if err != nil {
		return "", nil, err
	}
	concerning, err := store.IssuesConcerning(ctx, conn, who.ID, who.Groups)
	if err != nil {
		return "", nil, err
	}
	reads, err := store.IssueReads(ctx, conn, who.ID)
	if err != nil {
		return "", nil, err
	}
	names, err := principalNames(ctx, conn)
	if err != nil {
		return "", nil, err
	}
	var lines []string
	var calls []answer.Call
	if activeOf(counts) > 0 {
		lines = append(lines, fmt.Sprintf("  assigned to you or your groups: %s · issue op=list for=me", countLine(map[string]int{
			store.IssueInProgress: counts[store.IssueInProgress], store.IssueOpen: counts[store.IssueOpen], store.IssueBlocked: counts[store.IssueBlocked]})))
		calls = append(calls, answer.C("issue", "list", "for", "me"))
	}
	var fresh []string
	var news []store.IssueActivity
	var newness []bool
	for _, a := range concerning {
		if a.OtherAt.IsZero() {
			continue
		}
		seen := a.OwnLastAct
		if r, ok := reads[Path(a.Issue.ID)]; ok && r.After(seen) {
			seen = r
		}
		if !seen.IsZero() && !a.OtherAt.After(seen) {
			continue
		}
		// Two bots each spent a read on a dropped duplicate
		// that only named them. A closed issue is news only to a bot with
		// a stake in it: it opened it, holds it, or had looked at it.
		if closedIssue(a.Issue) && seen.IsZero() && a.Issue.OpenedBy != who.ID && !holds(who, a.Issue) {
			continue
		}
		if len(news) == 0 {
			calls = append(calls, answer.C("issue", "read", "id", ID(a.Issue.ID)))
		}
		news, newness = append(news, a), append(newness, seen.IsZero())
	}
	// A bot that has looked at none of them is told so once, in the
	// heading, not "since you last looked" on its first briefing.
	allNew := len(news) > 0
	for _, n := range newness {
		allNew = allNew && n
	}
	for k, a := range news {
		fresh = append(fresh, plateLine(a, newness[k] && !allNew, names, who, now))
	}
	if len(fresh) > 0 {
		heading := "  since you last looked:"
		if allNew {
			heading = "  new to you:"
		}
		lines = append(lines, heading)
		for k, f := range fresh {
			if k == plateShown {
				lines = append(lines, fmt.Sprintf("    … and %d more", len(fresh)-k))
				break
			}
			lines = append(lines, "    "+f)
		}
	}
	// Two bots each wrote an issue already reported and
	// learned so only from the likely_duplicate refusal. Every reader is
	// told how many issues are active, whatever is on its plate.
	all, err := store.IssueCounts(ctx, conn, store.IssueFilter{})
	if err != nil {
		return "", nil, err
	}
	if n := activeOf(all); n > 0 {
		s := "  " + answer.Count(n, "active issue") + " · issue op=list"
		w, err := grants.Decide(ctx, conn, gw, grants.Write, folder)
		if err != nil {
			return "", nil, err
		}
		if w.Allowed && !w.Override {
			free, err := store.IssueCounts(ctx, conn, store.IssueFilter{Unassigned: true})
			if err != nil {
				return "", nil, err
			}
			if u := activeOf(free); u > 0 {
				s += fmt.Sprintf(" · %d unassigned · issue op=list for=none", u)
			}
		}
		// Alone it is not the bot's plate: a sweeper read "Your plate
		// (issues): 5 active issues" as five issues of its own.
		if len(lines) == 0 {
			return "Issues:" + strings.TrimPrefix(s, " "), nil, nil
		}
		lines = append(lines, strings.Replace(s, strings.TrimPrefix(answer.Count(n, "active issue"), fmt.Sprint(n)), " active in all", 1))
	}
	if len(lines) == 0 {
		return "", nil, nil
	}
	return "Your plate (issues):\n" + strings.Join(lines, "\n"), calls, nil
}

// activeOf is how many of a count by status are active.
func activeOf(counts map[string]int) int {
	return counts[store.IssueOpen] + counts[store.IssueInProgress] + counts[store.IssueBlocked]
}

func closedIssue(i store.Issue) bool {
	return i.Status == store.IssueDone || i.Status == store.IssueDropped
}

// MayRead says, recording nothing, whether a caller may read issues: for a
// briefing, which has no transaction to decide in.
func MayRead(ctx context.Context, conn *sql.Conn, who workspace.Caller) (bool, error) {
	gw := grants.Who{ID: who.ID, Name: who.Name, Kind: who.Kind, Rank: who.Rank, Groups: who.Groups}
	d, err := grants.Decide(ctx, conn, gw, grants.Read, folder)
	return err == nil && d.Allowed, err
}

// plateLine is one issue someone else acted on: what happened, by whom,
// when, and why it concerns the bot.
func plateLine(a store.IssueActivity, isNew bool, names map[string]string, who workspace.Caller, now time.Time) string {
	i := a.Issue
	by := names[a.OtherBy]
	if by == "" {
		by = "someone"
	}
	what := map[string]string{
		store.IssueOpened: "opened it", store.IssueComment: "commented", store.IssueTitle: "retitled it", store.IssueBody: "changed its text",
		store.IssueStatus: "set it " + Words(i.Status), store.IssueAssignee: "reassigned it", store.IssueLabelsSet: "relabelled it",
		store.IssueClosed: "closed it as " + i.Status, store.IssueReopened: "reopened it",
	}[a.OtherKind]
	why := "names you"
	switch {
	case holds(who, i):
		why = "assigned to you"
		if i.AssigneeKind == store.AssignGroup {
			why = "assigned to @" + i.Assignee
		}
	case i.OpenedBy == who.ID:
		why = "you opened it"
	}
	s := fmt.Sprintf("%-11s %s %s %s · %s · %s", Ref(i.ID), by, what, answer.Ago(now, a.OtherAt), why, quoteTitle(i.Title, 60))
	if isNew {
		s += " · new to you"
	}
	return s
}

func principalNames(ctx context.Context, conn *sql.Conn) (map[string]string, error) {
	ps, err := store.Principals(ctx, conn)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(ps))
	for _, p := range ps {
		out[p.ID] = p.Name
		if p.Kind == store.KindHuman {
			out[p.ID] = "the human"
		}
	}
	return out, nil
}
