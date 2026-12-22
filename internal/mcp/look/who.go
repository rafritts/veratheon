package look

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// principal is look at=@name for a bot, a guest or the human: who it is,
// its groups, its home folder and what it is custodian of.
func (v *viewer) principal(ctx context.Context, p store.Principal) (answer.Answer, error) {
	tx := v.tx
	is := refs.Target{What: refs.Principal, Principal: p}.Is()
	var b strings.Builder
	fmt.Fprintf(&b, "look: @%s  (%s)", p.Name, is)
	if p.Describes != "" {
		fmt.Fprintf(&b, "\n  says it is: %s", answer.Clip(p.Describes, 100))
	}
	if p.Purpose != "" {
		fmt.Fprintf(&b, "\n  purpose: %s", answer.Clip(p.Purpose, 160))
	}
	fmt.Fprintf(&b, "\n  joined %s", answer.Ago(tx.Now, p.CreatedAt))
	if p.Evicted {
		fmt.Fprintf(&b, " · evicted %s; what it filed stays where it is", answer.Ago(tx.Now, p.EvictedAt))
	}
	groups, err := store.GroupsOf(ctx, tx.Conn, p)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(groups) > 0 {
		b.WriteString("\n  groups: " + strings.Join(sortedCopy(groups), ", "))
	} else {
		b.WriteString("\n  groups: none")
	}
	home := workspace.Caller{Name: p.Name, Kind: p.Kind}.HomeFolder()
	var next []answer.Call
	if home != "" {
		seen, hidden, err := v.under(home)
		if err != nil {
			return answer.Answer{}, err
		}
		fmt.Fprintf(&b, "\n  home folder: %s · %s you can read", home, answer.Count(len(seen), "note"))
		if hidden > 0 {
			fmt.Fprintf(&b, " (+%d you hold no Grant to read)", hidden)
		}
		if len(seen) > 0 {
			next = append(next, answer.C("look", "", "at", home))
		}
	}
	if p.Kind.Agent() && mayKnowGrants(tx.Caller, p) {
		line, err := grantsLine(ctx, tx, p, groups)
		if err != nil {
			return answer.Answer{}, err
		}
		b.WriteString(line)
	}
	held, err := store.CustodyHeldBy(ctx, tx.Conn, p.ID)
	if err != nil {
		return answer.Answer{}, err
	}
	var custody []string
	for _, c := range held {
		if c.Kind == "table" {
			custody = append(custody, "table "+c.Target)
		} else {
			custody = append(custody, c.Target)
			if len(next) < 3 {
				next = append(next, answer.C("look", "", "at", c.Target))
			}
		}
	}
	switch {
	case len(custody) > 0:
		b.WriteString("\n  custodian of: " + strings.Join(custody, ", "))
	case home != "":
		b.WriteString("\n  custodian of: its home folder only")
	}
	for _, g := range sortedCopy(groups) {
		if len(next) >= 4 {
			break
		}
		if g != store.GroupEveryone {
			next = append(next, answer.C("look", "", "at", "@"+g))
		}
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	return answer.Answer{Body: b.String(), Next: append(next, answer.C("look", ""))}, nil
}

// mayKnowGrants reports whether the caller is shown p's Grants: the
// Chief of Staff and the librarian, who make Grants, the human, and p
// itself. Another bot sees who p is, not what it may reach.
func mayKnowGrants(c workspace.Caller, p store.Principal) bool {
	switch c.Rank {
	case store.RankChiefOfStaff, store.RankLibrarian, store.RankHuman:
		return true
	}
	return c.ID == p.ID
}

// grantsLine is p's Grants as its briefing words them, each with how it
// holds it, so a Grant already held is not made again.
func grantsLine(ctx context.Context, tx *workspace.Tx, p store.Principal, groups []string) (string, error) {
	list, err := store.GrantsFor(ctx, tx.Conn, p.ID, groups)
	if err != nil {
		return "", err
	}
	gs := make([]string, 0, len(list))
	for _, g := range list {
		l, _ := grants.ParseLevel(g.Level)
		via := "by name"
		if g.Group != "" {
			via = "through group " + g.Group
		}
		gs = append(gs, grants.Described(l, grants.FromGrant(g))+", "+via)
	}
	if len(gs) > maxGrantsShown {
		rest := "library op=describe who=@" + p.Name
		if tx.Caller.ID == p.ID {
			rest = "enter op=briefing"
		}
		gs = append(gs[:maxGrantsShown], fmt.Sprintf("%d more: %s lists them all", len(list)-maxGrantsShown, rest))
	}
	if len(gs) == 0 {
		return "\n  Grants: none, besides manage in its home folder", nil
	}
	return fmt.Sprintf("\n  Grants (%d, besides manage in its home folder): %s", len(list), strings.Join(gs, "; ")), nil
}

// maxGrantsShown keeps a bot's view about a screen.
const maxGrantsShown = 12

// group is look at=@group: its purpose, its members and the Grants made
// to it.
func (v *viewer) group(ctx context.Context, g store.Group) (answer.Answer, error) {
	tx := v.tx
	var members []string
	if g.Name == store.GroupEveryone {
		for _, p := range v.people.All() {
			if p.Kind == store.KindBot && !p.Evicted {
				members = append(members, p.Name)
			}
		}
	} else {
		ids, err := store.GroupMembers(ctx, tx.Conn, g.Name)
		if err != nil {
			return answer.Answer{}, err
		}
		for _, id := range ids {
			members = append(members, v.people.Name(id))
		}
		members = sortedCopy(members)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "look: @%s  (group)", g.Name)
	if g.Purpose != "" {
		fmt.Fprintf(&b, "\n  purpose: %s", answer.Clip(g.Purpose, 160))
	}
	from := min(v.from, len(members))
	shown := members[from:min(len(members), from+FolderItems)]
	fmt.Fprintf(&b, "\n  members (%d): %s", len(members), strings.Join(shown, ", "))
	if rest := len(members) - from - len(shown); rest > 0 {
		fmt.Fprintf(&b, " · %d more: look at=@%s from=%d", rest, g.Name, from+len(shown))
	}
	if g.Name == store.GroupEveryone {
		b.WriteString("\n  every team bot is in it; guests are not: find kind=guest lists them")
	}
	list, err := store.GrantsFor(ctx, tx.Conn, "", []string{g.Name})
	if err != nil {
		return answer.Answer{}, err
	}
	var gs []string
	for _, gr := range list {
		l, _ := grants.ParseLevel(gr.Level)
		gs = append(gs, grants.Described(l, grants.FromGrant(gr)))
	}
	if len(gs) == 0 {
		b.WriteString("\n  Grants: none made to this group")
	} else {
		b.WriteString("\n  Grants: " + strings.Join(gs, "; "))
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	a := answer.Answer{Body: b.String()}
	for i := 0; i < len(shown) && i < 3; i++ {
		a.Next = append(a.Next, answer.C("look", "", "at", "@"+shown[i]))
	}
	return a, nil
}
