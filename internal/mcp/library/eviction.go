package library

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Evict removes a bot or guest from the workspace, with every side effect
// section 5 lists: it leaves every group, Grants made to it by name are
// removed, and custody of everything it held passes to the librarian. Its
// PAT stops on its next call; what it filed stays where it is. The caller
// has already decided the rank allows it. It returns the status block.
// library op=evict, staff op=evict and the human API all evict through it.
func Evict(ctx context.Context, tx *workspace.Tx, p store.Principal) (*answer.Status, error) {
	if !p.Kind.Agent() {
		return nil, obs.E(obs.BadRequest, "a human cannot be evicted", nil)
	}
	groups, err := store.GroupsOf(ctx, tx.Conn, p)
	if err != nil {
		return nil, err
	}
	var stored []string
	for _, g := range groups {
		if g != store.GroupEveryone {
			stored = append(stored, g)
		}
	}
	byName, err := store.GrantsFor(ctx, tx.Conn, p.ID, nil)
	if err != nil {
		return nil, err
	}
	var grantNames []string
	for _, g := range byName {
		if g.PrincipalID == p.ID {
			grantNames = append(grantNames, g.Level+" on "+onText(g))
		}
	}
	_, filed, err := store.NotesUnder(ctx, tx.Conn, workspace.Caller{Name: p.Name, Kind: p.Kind}.HomeFolder(), 0)
	if err != nil {
		return nil, err
	}

	if err := store.Evict(ctx, tx.Conn, p.ID, tx.Now); err != nil {
		return nil, err
	}
	if _, err := store.LeaveAllGroups(ctx, tx.Conn, p.ID); err != nil {
		return nil, err
	}
	if _, err := store.DeleteGrantsTo(ctx, tx.Conn, p.ID); err != nil {
		return nil, err
	}
	held, err := store.ReleaseCustody(ctx, tx.Conn, p.ID, tx.Now)
	if err != nil {
		return nil, err
	}
	if err := recordEviction(ctx, tx, p, groups, byName, held); err != nil {
		return nil, err
	}
	if err := store.DropCodesReplacing(ctx, tx.Conn, p.ID); err != nil {
		return nil, err
	}
	// An evicted bot can work nothing, so what it was assigned waits for
	// someone else again.
	freed, err := store.UnassignIssues(ctx, tx.Conn, store.AssignPrincipal, p.ID, tx.Caller.ID, p.Name+" was evicted", tx.Now)
	if err != nil {
		return nil, err
	}
	released, err := store.ReleaseQueueItems(ctx, tx.Conn, p.ID, tx.Caller.ID, p.Name+" was evicted", tx.Now)
	if err != nil {
		return nil, err
	}
	var custody []string
	for _, c := range held {
		if c.Kind == "table" {
			custody = append(custody, "table "+c.Target)
		} else {
			custody = append(custody, c.Target)
		}
	}
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return nil, err
	}
	lib := people.Custodian(tx, "")

	parts := []string{p.Name + " evicted: its PAT stops on its next call"}
	parts = append(parts, fmt.Sprintf("left %d group%s%s", len(stored), plural(len(stored)), paren(stored)))
	parts = append(parts, fmt.Sprintf("%d Grant%s by name removed%s", len(grantNames), plural(len(grantNames)), paren(grantNames)))
	parts = append(parts, fmt.Sprintf("custody of %d thing%s%s handed to %s", len(custody), plural(len(custody)), paren(custody), lib))
	if len(freed) > 0 {
		parts = append(parts, fmt.Sprintf("%d active issue%s assigned to it now unassigned%s", len(freed), plural(len(freed)), paren(issueRefs(freed))))
	}
	if len(released) > 0 {
		var ids []string
		for _, it := range released {
			ids = append(ids, "#queues/"+it.Queue+"/"+strconv.FormatInt(it.ID, 10))
		}
		parts = append(parts, fmt.Sprintf("%d queue item%s it held put back to waiting%s", len(released), plural(len(released)), paren(ids)))
	}
	var checks answer.Checks
	checks.Add("what it filed", fmt.Sprintf("stays where it is (%d notes in its home folder)", filed))
	checks.Add("Grants to its groups", "unchanged")
	checks.Add("unused codes for a new PAT for it", "withdrawn")
	return &answer.Status{
		Did:     fmt.Sprintf("evict  %s (%s)", p.Name, rankWord(p)),
		Where:   "home folder " + workspace.Caller{Name: p.Name, Kind: p.Kind}.HomeFolder(),
		Changed: strings.Join(parts, " · "),
		Checked: checks,
		NoUndo:  "an eviction cannot be undone; to bring the bot back, make a new code for it (library op=code), and it arrives under a new PAT",
	}, nil
}

func paren(items []string) string {
	if len(items) == 0 {
		return ""
	}
	return " (" + capList(items) + ")"
}

// rankWord is a principal's rank in the words bots are taught.
func rankWord(p store.Principal) string {
	switch p.Rank {
	case store.RankChiefOfStaff:
		return "Chief of Staff"
	case store.RankLibrarian:
		return "librarian"
	case store.RankWorking:
		return "working bot"
	case store.RankHuman:
		return "human"
	}
	return "guest"
}

// issueRefs names issues as references: #issues/14.
func issueRefs(ids []int64) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = "#issues/" + strconv.FormatInt(id, 10)
	}
	return out
}
