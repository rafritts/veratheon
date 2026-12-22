package watch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// judged is one Grant with its reach and use, and what is odd about it.
type judged struct {
	g      store.Grant
	reach  map[string]bool
	u      grantUse
	unused bool // no covered call in the window by anyone it reaches
	wider  bool // write or manage, but only read with in the window
	orphan bool // made by name to a bot that is evicted
}

// judge works out the use of each Grant over the last n days.
func judge(ctx context.Context, tx *workspace.Tx, people *roster.People, gs []store.Grant, n int) ([]judged, error) {
	uses, err := usesSince(ctx, tx, nil, tx.Now.Add(-time.Duration(n)*24*time.Hour))
	if err != nil {
		return nil, err
	}
	out := make([]judged, 0, len(gs))
	for _, g := range gs {
		reach, err := reachOf(ctx, tx, people, g)
		if err != nil {
			return nil, err
		}
		j := judged{g: g, reach: reach, u: usedBy(g, reach, uses)}
		if g.PrincipalID != "" {
			if p, ok := byID(people, g.PrincipalID); ok && p.Evicted {
				j.orphan = true
			}
		}
		j.unused = j.u.reads+j.u.writes == 0
		j.wider = !j.unused && g.Level != "read" && j.u.writes == 0
		out = append(out, j)
	}
	return out, nil
}

// allGrants is every Grant with its use, the unused first.
func allGrants(ctx context.Context, tx *workspace.Tx, people *roster.People, n int) (answer.Answer, error) {
	gs, err := store.AllGrants(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	js, err := judge(ctx, tx, people, gs, n)
	if err != nil {
		return answer.Answer{}, err
	}
	var unused, wider, orphan []judged
	for _, j := range js {
		switch {
		case j.orphan:
			orphan = append(orphan, j)
		case j.unused:
			unused = append(unused, j)
		case j.wider:
			wider = append(wider, j)
		}
	}
	tx.Count(obs.Counts{RowsReturned: int64(min(len(js), MaxList))})
	var b strings.Builder
	fmt.Fprintf(&b, "watch op=grants: %s · %d unused in the last %d days · %d wider than their use · %d to evicted bots",
		count(int64(len(js)), "Grant"), len(unused), n, len(wider), len(orphan))
	b.WriteString("\n  use is every allowed call, by a bot a Grant reaches, on something it covers; calls a bot's rank, custody or home folder allows count too")
	var next []answer.Call
	section := func(title string, list []judged, why string, offer bool) {
		if len(list) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n  %s (%s)%s:", title, ofTotal(min(len(list), MaxList), len(list)), why)
		for i, j := range list {
			if i == MaxList {
				b.WriteString("\n    … narrow with at= or bot=")
				break
			}
			b.WriteString("\n    " + grantLine(j.g, people, tx.Now, j.reach, j.u))
			if offer && len(next) < 3 {
				next = append(next, revokeCall(j.g, people))
			}
		}
	}
	section("to evicted bots", orphan, ": remove them", true)
	section("unused", unused, fmt.Sprintf(", no covered call in %d days", n), true)
	section("wider than their use", wider, ": write or manage, used only to read", true)
	var rest []judged
	for _, j := range js {
		if !j.orphan && !j.unused && !j.wider {
			rest = append(rest, j)
		}
	}
	section("in use", rest, "", false)
	if len(js) == 0 {
		b.WriteString("\n  no Grants: only rank, custody and home folders give access")
	}
	next = append(next, answer.C("library", "view"), answer.C("watch", "structure"))
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// grantsOfBot is every Grant that reaches one bot, judged by its own use.
func grantsOfBot(ctx context.Context, tx *workspace.Tx, people *roster.People, p store.Principal, n int) (answer.Answer, error) {
	groups, err := store.GroupsOf(ctx, tx.Conn, p)
	if err != nil {
		return answer.Answer{}, err
	}
	gs, err := store.GrantsFor(ctx, tx.Conn, p.ID, groups)
	if err != nil {
		return answer.Answer{}, err
	}
	js, err := judge(ctx, tx, people, gs, n)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "watch op=grants: @%s · %s · %s reach it · groups %s", p.Name, rankWord(p), count(int64(len(js)), "Grant"), orNone(strings.Join(groups, ", ")))
	b.WriteString("\n  always: manage in its home folder " + workspace.Caller{Name: p.Name, Kind: p.Kind}.HomeFolder() + "; manage where it is custodian")
	if p.Rank == store.RankLibrarian || p.Rank == store.RankChiefOfStaff {
		b.WriteString("\n  by rank: allowed everywhere; what no Grant covers is logged as an override")
	}
	fmt.Fprintf(&b, "\n  Grants (%s), use by everyone each reaches, last %d days:", ofTotal(min(len(js), MaxList), len(js)), n)
	if len(js) == 0 {
		b.WriteString(" none")
	}
	var next []answer.Call
	for i, j := range js {
		if i == MaxList {
			b.WriteString("\n    … library op=view who=@" + p.Name + " lists them all")
			break
		}
		flag := ""
		switch {
		case j.unused:
			flag = " ← unused"
		case j.wider:
			flag = " ← wider than its use"
		}
		b.WriteString("\n    " + grantLine(j.g, people, tx.Now, j.reach, j.u) + flag)
		if (j.unused || j.wider) && len(next) < 2 {
			next = append(next, revokeCall(j.g, people))
		}
	}
	tx.Count(obs.Counts{RowsReturned: int64(min(len(js), MaxList))})
	next = append(next, answer.C("watch", "bot", "bot", "@"+p.Name), answer.C("library", "describe", "who", "@"+p.Name))
	return answer.Answer{Body: b.String(), Next: next}, nil
}
