package library

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// dryRunLead heads every dry run, so the block cannot be mistaken for a
// change that happened.
const dryRunLead = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."

// finish makes the answer to a change. In a dry run the change was made
// and is rolled back by the service; the answer says so.
func finish(tx *workspace.Tx, st *answer.Status, lead string, next ...answer.Call) answer.Answer {
	marked(tx)
	a := answer.Answer{Status: st, Body: lead, Next: next}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = strings.TrimSpace(dryRunLead + "\n" + lead)
	}
	return a
}

// marked records the Chief of Staff's use of the librarian's tools as an
// override (ARCHITECTURE.md section 2: "by override").
func marked(tx *workspace.Tx) {
	if tx.Caller.Rank == store.RankChiefOfStaff {
		tx.MarkOverride()
	}
}

// whereOf is the where: line for what a Grant or custody is on: the area
// and the custodian.
func whereOf(ctx context.Context, tx *workspace.Tx, o grants.On) (string, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return "", err
	}
	switch o.Kind {
	case "folder":
		pl, err := locate.Path(ctx, tx, people, o.Name)
		return pl.String(), err
	case "area":
		a, err := store.AreaByName(ctx, tx.Conn, o.Name)
		if err != nil {
			return "", err
		}
		pl, err := locate.Path(ctx, tx, people, a.Folder)
		return pl.String(), err
	}
	c, _, err := store.CustodyOfTable(ctx, tx.Conn, o.Name)
	if err != nil {
		return "", err
	}
	return "table " + o.Name + " · custodian " + people.Custodian(tx, c.Custodian), nil
}

// itemsUnder counts the live notes a Grant on o reaches.
func itemsUnder(ctx context.Context, tx *workspace.Tx, o grants.On) (int, error) {
	folder := o.Name
	switch o.Kind {
	case "table":
		return 0, nil
	case "area":
		a, err := store.AreaByName(ctx, tx.Conn, o.Name)
		if err != nil {
			return 0, err
		}
		folder = a.Folder
	}
	_, total, err := store.NotesUnder(ctx, tx.Conn, folder, 0)
	return total, err
}
