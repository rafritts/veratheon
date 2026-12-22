package watch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var overviewOp = verb.Op{
	Name:    "overview",
	Summary: "The workspace on one screen: what needs attention first, bots by rank with last activity, areas with sizes and recent change, today and this week in figures.",
	Rank:    rank,
	Build: func(verb.Args) (verb.Work, error) {
		// Served while deletion is requested, so the team's watcher sees it.
		return verb.Work{Target: "watch", WhileDeleting: true, Run: overview}, nil
	},
}

func overview(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	all, err := measure(ctx, tx, "", "")
	if err != nil {
		return answer.Answer{}, err
	}
	open, err := scalar(ctx, tx.Conn, "count open desk requests", `SELECT count(*) FROM v_desk WHERE state = 'open'`)
	if err != nil {
		return answer.Answer{}, err
	}
	live := 0
	for _, a := range areas {
		if !a.Archived {
			live++
		}
	}
	var b strings.Builder
	if err := standingLines(ctx, tx, &b); err != nil {
		return answer.Answer{}, err
	}
	fmt.Fprintf(&b, "watch op=overview: %s · %s · %s · %s · at %s",
		rosterLine(people), count(int64(live), "area"), all.words(), count(open, "open desk request"),
		tx.Now.UTC().Format("2006-01-02 15:04 UTC"))
	midnight := time.Date(tx.Now.Year(), tx.Now.Month(), tx.Now.Day(), 0, 0, 0, 0, time.UTC)
	today, err := tallyOf(ctx, tx.Conn, sinceCond(midnight))
	if err != nil {
		return answer.Answer{}, err
	}
	week, err := tallyOf(ctx, tx.Conn, sinceCond(tx.Now.Add(-7*24*time.Hour)))
	if err != nil {
		return answer.Answer{}, err
	}
	fmt.Fprintf(&b, "\n  today (UTC): %s\n  last 7 days: %s", today.short(), week.short())
	decl24, decl7, err := declarationCounts(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	fmt.Fprintf(&b, "\n  declarations: %d in the last 24 hours, %d in the last 7 days", decl24, decl7)
	threads, err := scalar(ctx, tx.Conn, "count open comment threads", `SELECT count(*) FROM v_comment_threads WHERE state = 'open'`)
	if err != nil {
		return answer.Answer{}, err
	}
	fmt.Fprintf(&b, " · open comment threads: %d", threads)
	att, next, err := attention(ctx, tx, people, open, decl7, threads)
	if err != nil {
		return answer.Answer{}, err
	}
	fmt.Fprintf(&b, "\n  needs attention first (%d):", len(att))
	if len(att) == 0 {
		b.WriteString(" nothing: no open desk requests, no refusal clusters, no lapsed PATs, no inconsistencies, no declarations this week")
	}
	for _, a := range att {
		b.WriteString("\n    - " + a)
	}
	busiest, err := botsSection(ctx, tx, people, &b, midnight)
	if err != nil {
		return answer.Answer{}, err
	}
	if err := areasSection(ctx, tx, people, &b, areas); err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	if busiest != "" {
		next = append(next, answer.C("watch", "bot", "bot", "@"+busiest))
	}
	next = append(next, answer.C("watch", "digest"), answer.C("watch", "tree"))
	return answer.Answer{Body: b.String(), Next: next}, nil
}

func sinceCond(t time.Time) cond {
	var c cond
	c.add("at >= ?", store.FormatTime(t))
	return c
}

// rosterLine is "6 bots (1 Chief of Staff, 1 librarian, 3 working bots), 1
// guest, 2 evicted".
func rosterLine(people *roster.People) string {
	var cos, lib, working, guests, evicted int64
	for _, p := range people.All() {
		switch {
		case !p.Kind.Agent():
		case p.Evicted:
			evicted++
		case p.Kind == store.KindGuest:
			guests++
		case p.Rank == store.RankChiefOfStaff:
			cos++
		case p.Rank == store.RankLibrarian:
			lib++
		default:
			working++
		}
	}
	return fmt.Sprintf("%s (%d Chief of Staff, %d librarian, %s), %s, %d evicted",
		count(cos+lib+working, "bot"), cos, lib, count(working, "working bot"), count(guests, "guest"), evicted)
}

func declarationCounts(ctx context.Context, tx *workspace.Tx) (day, week int64, err error) {
	err = tx.Conn.QueryRowContext(ctx, `SELECT coalesce(sum(at >= ?), 0), count(*) FROM v_declarations WHERE at >= ?`,
		store.FormatTime(tx.Now.Add(-24*time.Hour)), store.FormatTime(tx.Now.Add(-7*24*time.Hour))).Scan(&day, &week)
	if err != nil {
		return 0, 0, obs.E(obs.Internal, "count declarations", err)
	}
	return day, week, nil
}

// botsSection lists the team by rank with last activity and calls today,
// and returns the busiest bot today.
func botsSection(ctx context.Context, tx *workspace.Tx, people *roster.People, b *strings.Builder, midnight time.Time) (string, error) {
	last, err := lastCalls(ctx, tx.Conn)
	if err != nil {
		return "", err
	}
	today, err := tallyByBot(ctx, tx.Conn, sinceCond(midnight))
	if err != nil {
		return "", err
	}
	calls := map[string]tally{}
	busiest := ""
	for _, t := range today {
		calls[t.ID] = t.tally
		if busiest == "" && t.ID != "" {
			if p, ok := byID(people, t.ID); ok && p.Kind.Agent() {
				busiest = p.Name
			}
		}
	}
	var team []store.Principal
	for _, p := range people.All() {
		if p.Kind.Agent() && !p.Evicted {
			team = append(team, p)
		}
	}
	byRank(team)
	const shown = 8
	fmt.Fprintf(b, "\n  bots by rank (%s):", ofTotal(min(len(team), shown), len(team)))
	for i, p := range team {
		if i == shown {
			b.WriteString("\n    … watch op=stats lists every caller")
			break
		}
		lc := "no recorded call"
		if t, ok := last[p.ID]; ok {
			lc = "last call " + ago(tx.Now, t)
		}
		t := calls[p.ID]
		fmt.Fprintf(b, "\n    %s%s · %s · today %s", answer.Pad(p.Name, 14), rankWord(p), lc, t.short())
	}
	return busiest, nil
}

func areasSection(ctx context.Context, tx *workspace.Tx, people *roster.People, b *strings.Builder, areas []store.Area) error {
	const shown = 8
	var live []store.Area
	for _, a := range areas {
		if !a.Archived {
			live = append(live, a)
		}
	}
	fmt.Fprintf(b, "\n  areas (%s):", ofTotal(min(len(live), shown), len(live)))
	for i, a := range live {
		if i == shown {
			b.WriteString("\n    … watch op=structure lists every area")
			break
		}
		h, err := measure(ctx, tx, a.Folder, a.Name)
		if err != nil {
			return err
		}
		brief, err := workBrief(ctx, tx, a.Folder)
		if err != nil {
			return err
		}
		if brief == "" {
			brief = h.brief()
		}
		line := fmt.Sprintf("%s· %s", answer.Pad(a.Folder, 12), brief)
		if !h.last.IsZero() {
			line += " · changed " + ago(tx.Now, h.last) + " by " + people.Name(h.lastBy)
		}
		loc, err := locate.Path(ctx, tx, people, a.Folder)
		if err != nil {
			return err
		}
		b.WriteString("\n    " + line + " · custodian " + loc.Custodian)
	}
	return nil
}

// standingLines puts the workspace's own state above everything else: a
// public workspace is read by anyone on the internet, an
// archived workspace refuses every change, and one whose deletion was
// requested serves only its settings, the briefing and this overview.
func standingLines(ctx context.Context, tx *workspace.Tx, b *strings.Builder) error {
	if public, err := store.Public(ctx, tx.Conn); err != nil {
		return err
	} else if public {
		b.WriteString("PUBLIC: anything filed here can be read by anyone on the internet; library op=workspace visibility=private stops that.\n")
	}
	if d, _, err := store.WorkspaceSetting(ctx, tx.Conn, store.SettingDeletion); err != nil {
		return err
	} else if d != "" {
		fmt.Fprintf(b, "DELETION REQUESTED at %s: deleted for good 30 days after that; library op=workspace delete=false keeps it.\n", d)
	}
	a, ok, err := store.Archived(ctx, tx.Conn)
	if err != nil || !ok {
		return err
	}
	fmt.Fprintf(b, "ARCHIVED at %s by %s: read only for everyone; library op=workspace archive=false brings it back.\n",
		store.FormatTime(a.At), orNobody(a.ByName))
	return nil
}

func orNobody(s string) string {
	if s == "" {
		return "someone no longer here"
	}
	return s
}

// workBrief is what a work area holds in place of notes: the issues and
// how many are active, or the queues and their work. "" for any other area.
func workBrief(ctx context.Context, tx *workspace.Tx, folder string) (string, error) {
	switch folder {
	case store.FolderQueue:
		return queue.Words(ctx, tx, true)
	case store.FolderIssue:
		c, err := store.IssueCounts(ctx, tx.Conn, store.IssueFilter{})
		if err != nil {
			return "", err
		}
		active := c[store.IssueOpen] + c[store.IssueInProgress] + c[store.IssueBlocked]
		return fmt.Sprintf("%s (%d blocked), %d closed · issue op=list", answer.Count(active, "active issue"), c[store.IssueBlocked], c[store.IssueDone]+c[store.IssueDropped]), nil
	}
	return "", nil
}
