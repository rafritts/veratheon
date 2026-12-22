package library

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var grantOp = verb.Op{
	Name:    "grant",
	Summary: "Make a Grant: who (a group or one bot) may read, write or manage a folder, a table or an area.",
	Args:    grantArgList,
	Mutates: true,
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		g, err := readGrantArgs(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: g.on.String(), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			w, on, ref, err := g.settle(ctx, tx)
			if err != nil || ref != nil {
				return answer.Answer{Refusal: ref}, err
			}
			res, err := makeGrant(ctx, tx, w, g.level, on)
			if err != nil {
				return answer.Answer{}, err
			}
			return finish(tx, res.status, "", answer.C("library", "view", "on", on.String()), answer.C("look", "", "at", w.Ref())), nil
		}}, nil
	},
}

// granted is what making a Grant did.
type granted struct {
	already bool
	gained  []shift
	status  *answer.Status
}

// GrantToBot makes a Grant to one bot by name and returns the status block
// that reports it. desk op=resolve makes a requested Grant through it. on
// must already be settled with grants.Resolve.
func GrantToBot(ctx context.Context, tx *workspace.Tx, p store.Principal, level grants.Level, on grants.On) (*answer.Status, error) {
	g, err := makeGrant(ctx, tx, who{bot: &p}, level, on)
	return g.status, err
}

// makeGrant makes the Grant to w and says what it changed: who gains what,
// how far it reaches through the group, and how many held that level on
// the target before and after.
func makeGrant(ctx context.Context, tx *workspace.Tx, w who, level grants.Level, on grants.On) (granted, error) {
	g := w.grant(level.String(), on.Kind, on.Name)
	g.MadeBy, g.MadeAt = tx.Caller.ID, tx.Now
	t := on.Target()
	before, err := holdings(ctx, tx, t)
	if err != nil {
		return granted{}, err
	}
	already, err := store.HasGrant(ctx, tx.Conn, g)
	if err != nil {
		return granted{}, err
	}
	if !already {
		if err := store.InsertGrant(ctx, tx.Conn, g); err != nil {
			return granted{}, err
		}
		if err := recordStructure(ctx, tx, store.StructGrant, grantTarget(w, on.String()), "", level.String()); err != nil {
			return granted{}, err
		}
	}
	after, err := holdings(ctx, tx, t)
	if err != nil {
		return granted{}, err
	}
	reach, err := members(ctx, tx, w)
	if err != nil {
		return granted{}, err
	}
	where, err := whereOf(ctx, tx, on)
	if err != nil {
		return granted{}, err
	}
	items, err := itemsUnder(ctx, tx, on)
	if err != nil {
		return granted{}, err
	}

	gained := shifts(before, after)
	var checks answer.Checks
	via := ""
	if w.group != nil {
		via = " through group " + w.group.Name
	}
	empty := w.group != nil && len(reach) == 0
	if empty {
		checks.Add("reaches", "no bot yet: group "+w.group.Name+" has no members; whoever joins it gains this Grant")
	} else {
		checks.Add("reaches", fmt.Sprintf("%s%s", bots(len(reach)), via))
	}
	checks.Add(level.String()+" or more on "+on.String(), fmt.Sprintf("%s before, %s after", bots(atLeast(before, level)), bots(atLeast(after, level))))
	if on.Kind != "table" {
		checks.Add("items covered", answer.Count(items, "note"))
	}
	checks.Add("library/", "not touched (no Grant can be made on it)")

	changed := "nobody gains anything: everyone it reaches already held " + level.String() + " or more"
	switch {
	case already:
		changed = "nothing: this Grant already existed"
	case len(gained) > 0:
		changed = fmt.Sprintf("%s gain%s: %s", bots(len(gained)), plural1(len(gained)), listShifts(gained))
	case empty:
		changed = fmt.Sprintf("the Grant is made and waits for members: group %s is empty, so it will apply to whoever joins (library op=join, or a code with groups=[\"%s\"])",
			w.group.Name, w.group.Name)
	}
	undo := grantCall("revoke", w, level, on)
	st := &answer.Status{
		Did:     fmt.Sprintf("library grant  %s on %s to %s", level, on, w),
		Where:   where,
		Changed: changed,
		Checked: checks,
		Undo:    &undo,
	}
	if already {
		st.Undo, st.NoUndo = nil, "nothing to undo: the Grant was there before"
	}
	return granted{already: already, gained: gained, status: st}, nil
}

// plural1 is the verb ending that agrees with a count: "1 bot gains",
// "2 bots gain".
func plural1(n int) string {
	if n == 1 {
		return "s"
	}
	return ""
}
