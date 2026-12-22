package look

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// guestRoster is what look at=guests/ adds for a caller who may read
// guests/: every guest, what it says it is, when its PAT lapses and what it
// has filed (VERATHEON_APP.md section 4, "Principals").
func (v *viewer) guestRoster(ctx context.Context) (string, error) {
	tx := v.tx
	if !tx.May(grants.Read, grants.Folder(store.AreaGuests+"/")) {
		return "", nil
	}
	var guests []store.Principal
	for _, p := range v.people.All() {
		if p.Kind == store.KindGuest {
			guests = append(guests, p)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n  guests (%d of %d):", min(len(guests), FolderItems), len(guests))
	if len(guests) == 0 {
		b.WriteString(" none; library op=code kind=guest makes a code for one")
	}
	for i, p := range guests {
		if i == FolderItems {
			fmt.Fprintf(&b, "\n    … and %d more", len(guests)-FolderItems)
			break
		}
		filed := 0
		home := store.AreaGuests + "/" + p.Name + "/"
		for _, n := range v.notes {
			if strings.HasPrefix(n.Path, home) {
				filed++
			}
		}
		state, err := guestState(ctx, v, p)
		if err != nil {
			return "", err
		}
		_, asked, err := store.DeskList(ctx, tx.Conn, store.DeskFilter{FiledBy: p.ID, Limit: 0})
		if err != nil {
			return "", err
		}
		says := ""
		if p.Describes != "" {
			says = " (" + answer.Clip(p.Describes, 40) + ")"
		}
		fmt.Fprintf(&b, "\n    @%s%s · %s · filed %s · %d desk request%s", p.Name, says, state, answer.Count(filed, "note"), asked, map[bool]string{true: "", false: "s"}[asked == 1])
	}
	return b.String(), nil
}

func guestState(ctx context.Context, v *viewer, p store.Principal) (string, error) {
	if p.Evicted {
		return "evicted " + answer.Ago(v.tx.Now, p.EvictedAt), nil
	}
	c, found, err := store.ActiveCredential(ctx, v.tx.Conn, p.ID)
	switch {
	case err != nil:
		return "", err
	case !found || c.LapsesAt.IsZero():
		return "no PAT lapse recorded", nil
	case c.Lapsed(v.tx.Now):
		return "PAT lapsed " + store.FormatTime(c.LapsesAt), nil
	}
	return "PAT lapses " + store.FormatTime(c.LapsesAt), nil
}

// whoElse is one line of who else is here, by rank, with the way in.
func (v *viewer) whoElse() string {
	var named []string
	working, guests := 0, 0
	for _, p := range v.people.All() {
		if p.Evicted || !p.Kind.Agent() || p.ID == v.tx.Caller.ID {
			continue
		}
		switch p.Rank {
		case store.RankChiefOfStaff:
			named = append(named, "Chief of Staff @"+p.Name)
		case store.RankLibrarian:
			named = append(named, "librarian @"+p.Name)
		case store.RankWorking:
			working++
		default:
			guests++
		}
	}
	if working > 0 {
		named = append(named, answer.Count(working, "working bot"))
	}
	if guests > 0 {
		named = append(named, answer.Count(guests, "guest"))
	}
	if len(named) == 0 {
		return "who else is here: nobody yet"
	}
	return "who else is here: " + strings.Join(named, ", ") + " · look at=@<name> for one"
}
