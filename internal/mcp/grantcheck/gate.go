// Package grantcheck asks Grant questions the way a verb answers them: a
// refusal in the documented shape, what the caller holds, which notes a
// call may read, which references link, and what a view leaves closed.
package grantcheck

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Gate answers "may the caller read this note?" for many notes in one call.
// A note's Grants are decided by the folder it sits in (home folder,
// custody and folder Grants all go by folder), so one decision per folder
// is enough.
type Gate struct {
	tx   *workspace.Tx
	memo map[string]bool
}

// NewGate makes a Gate for one call.
func NewGate(tx *workspace.Tx) *Gate { return &Gate{tx: tx, memo: map[string]bool{}} }

// Readable reports whether the caller may read the note at path. It goes
// through tx.Allow, so a read made by rank alone is logged as an override.
func (g *Gate) Readable(path string) (bool, error) {
	folder := itempath.FolderOf(path)
	if ok, seen := g.memo[folder]; seen {
		return ok, nil
	}
	err := g.tx.Allow(grants.Read, grants.Item(path))
	ok := err == nil
	if err != nil && !isGrantRefusal(err) {
		return false, err
	}
	g.memo[folder] = ok
	return ok, nil
}

func isGrantRefusal(err error) bool {
	switch obs.CodeOf(err) {
	case obs.NoReadGrant, obs.NoWriteGrant, obs.NoManageGrant:
		return true
	}
	return false
}

// Allow checks a Grant before a read or a write. A missing Grant comes back
// as a refusal in the documented shape: what is missing, what the caller
// does hold and through what, the custodian, and how to ask.
func Allow(ctx context.Context, tx *workspace.Tx, people *roster.People, level grants.Level, target grants.Target) (*answer.Refusal, error) {
	err := tx.Allow(level, target)
	if err == nil {
		return nil, nil
	}
	if !isGrantRefusal(err) {
		return nil, err
	}
	d, err2 := tx.Decide(level, target)
	if err2 != nil {
		return nil, err2
	}
	fix := answer.AskForGrant(d.Missing)
	r := &answer.Refusal{Code: obs.CodeOf(err), Missing: d.Missing, Have: Have(d), Fix: &fix}
	if target.Kind == grants.KindItem || target.Kind == grants.KindFolder {
		pl, err := locate.Path(ctx, tx, people, target.Name)
		if err != nil {
			return nil, err
		}
		r.Custodian = pl.Custodian
	}
	return r, nil
}

// AskFor says how to ask for a missing Grant, in a sentence: the desk call
// that files the request.
func AskFor(missing string) string {
	return "ask for it with " + answer.AskForGrant(missing).String()
}

// Have says what a decision found the caller holds: "read, through group
// cs-reps", or "nothing here".
func Have(d grants.Decision) string {
	if d.Held == grants.None {
		return "nothing here"
	}
	via := d.Via
	switch via {
	case "home folder":
		via = "through your home folder"
	case "custody":
		via = "as its custodian"
	case "library":
		via = "as every principal does in library/"
	case "rank":
		via = "by your rank"
	case "guest tables":
		via = "through your own guest tables"
	default:
		via = "through " + via
	}
	return d.Held.String() + ", " + via
}
