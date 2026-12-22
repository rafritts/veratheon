package watch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// useDays is how far back a Grant's use is counted.
const useDays = 30

// standing writes what a bot stands on: groups, every Grant that reaches
// it with how much it used each in the last useDays days, custody, and its
// PAT.
func standing(ctx context.Context, tx *workspace.Tx, b *strings.Builder, p store.Principal) error {
	groups, err := store.GroupsOf(ctx, tx.Conn, p)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  groups: %s · home folder %s (manage, always)", orNone(strings.Join(groups, ", ")),
		workspace.Caller{Name: p.Name, Kind: p.Kind}.HomeFolder())
	if p.Rank == store.RankLibrarian || p.Rank == store.RankChiefOfStaff {
		b.WriteString("\n  by rank: allowed everywhere; calls no Grant covers are logged as overrides")
	}
	gs, err := store.GrantsFor(ctx, tx.Conn, p.ID, groups)
	if err != nil {
		return err
	}
	uses, err := usesSince(ctx, tx, []string{p.ID}, tx.Now.Add(-useDays*24*time.Hour))
	if err != nil {
		return err
	}
	reach := map[string]bool{p.ID: true}
	var lines []string
	for _, g := range gs {
		via := "by name"
		if g.Group != "" {
			via = "through group " + g.Group
		}
		u := usedBy(g, reach, uses)
		used := "unused"
		if u.reads+u.writes > 0 {
			used = fmt.Sprintf("used %s, %s", count(u.reads, "read"), count(u.writes, "write"))
		}
		lines = append(lines, fmt.Sprintf("%s on %s, %s · %s", g.Level, grantOn(g), via, used))
	}
	fmt.Fprintf(b, "\n  Grants (%s, use in the last %d days):", ofTotal(min(len(lines), MaxList), len(lines)), useDays)
	if len(lines) == 0 {
		b.WriteString(" none")
	}
	for i, l := range lines {
		if i == MaxList {
			b.WriteString("\n    … watch op=grants bot=@" + p.Name + " for the rest")
			break
		}
		b.WriteString("\n    " + l)
	}
	held, err := store.CustodyHeldBy(ctx, tx.Conn, p.ID)
	if err != nil {
		return err
	}
	var custody []string
	for _, c := range held {
		if c.Kind == "table" {
			custody = append(custody, "table "+c.Target)
		} else {
			custody = append(custody, c.Target)
		}
	}
	b.WriteString("\n  custodian of: " + orNone(capJoin(custody, 6)))
	cr, found, err := store.ActiveCredential(ctx, tx.Conn, p.ID)
	switch {
	case err != nil:
		return err
	case !found:
		b.WriteString("\n  PAT: none active")
	case cr.LapsesAt.IsZero():
		fmt.Fprintf(b, "\n  PAT: issued %s · lasts until it is evicted", ago(tx.Now, cr.CreatedAt))
	case cr.Lapsed(tx.Now):
		fmt.Fprintf(b, "\n  PAT: issued %s · LAPSED %s: library op=evict who=@%s, or library op=code for=@%s for a new one",
			ago(tx.Now, cr.CreatedAt), ago(tx.Now, cr.LapsesAt), p.Name, p.Name)
	default:
		fmt.Fprintf(b, "\n  PAT: issued %s · lapses %s", ago(tx.Now, cr.CreatedAt), stamp(cr.LapsesAt, tx.Now))
	}
	return nil
}
