package watch

import (
	"context"
	"sort"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// findBot finds any principal by name, evicted ones included: watch looks
// at what a bot did after it is gone too. A name that is nobody's is a
// refusal offering the nearest names.
func findBot(people *roster.People, name string) (store.Principal, *answer.Refusal) {
	if p, ok := people.ByName(name); ok {
		return p, nil
	}
	var cands []string
	for _, p := range people.All() {
		cands = append(cands, "@"+p.Name)
	}
	near := refs.Nearest("@"+name, cands, 3)
	r := &answer.Refusal{Code: obs.NotFound, Why: "There is no bot named @" + name + " in this workspace.", Closest: near}
	fix := answer.C("watch", "overview")
	if len(near) > 0 {
		fix = answer.C("watch", "bot", "bot", near[0])
	}
	r.Fix = &fix
	return store.Principal{}, r
}

// groupMembers is the ids of a group's members, every team bot for
// everyone, or a refusal naming the nearest groups.
func groupMembers(ctx context.Context, tx *workspace.Tx, people *roster.People, name string) ([]string, *answer.Refusal, error) {
	g, err := store.GroupByName(ctx, tx.Conn, name)
	if obs.CodeOf(err) == obs.NotFound {
		gs, err := store.Groups(ctx, tx.Conn)
		if err != nil {
			return nil, nil, err
		}
		var cands []string
		for _, g := range gs {
			cands = append(cands, "@"+g.Name)
		}
		fix := answer.C("library", "view")
		return nil, &answer.Refusal{Code: obs.NotFound, Why: "There is no group named @" + name + ".",
			Closest: refs.Nearest("@"+name, cands, 3), Fix: &fix}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if g.Name == store.GroupEveryone {
		ids := []string{}
		for _, p := range people.All() {
			if p.Kind == store.KindBot {
				ids = append(ids, p.ID)
			}
		}
		return ids, nil, nil
	}
	ids, err := store.GroupMembers(ctx, tx.Conn, g.Name)
	if ids == nil {
		ids = []string{}
	}
	return ids, nil, err
}

// rankWord is what a principal is: "Chief of Staff", "librarian",
// "working bot", "guest", "the human", with "evicted " in front when it is.
func rankWord(p store.Principal) string {
	return refs.Target{What: refs.Principal, Principal: p}.Is()
}

// rankOrder sorts principals from the top: the human, the Chief of Staff,
// the librarian, working bots, guests.
func rankOrder(p store.Principal) int {
	switch p.Rank {
	case store.RankHuman:
		return 0
	case store.RankChiefOfStaff:
		return 1
	case store.RankLibrarian:
		return 2
	case store.RankWorking:
		return 3
	}
	return 4
}

// byRank sorts principals by rank, then name; evicted ones last.
func byRank(ps []store.Principal) {
	sort.SliceStable(ps, func(i, j int) bool {
		a, b := ps[i], ps[j]
		if a.Evicted != b.Evicted {
			return !a.Evicted
		}
		if rankOrder(a) != rankOrder(b) {
			return rankOrder(a) < rankOrder(b)
		}
		return a.Name < b.Name
	})
}

// nameOf names a v_log principal id: a name, or what an empty id means.
func nameOf(people *roster.People, id string) string {
	if id == "" {
		return "(no valid PAT)"
	}
	return people.Name(id)
}
