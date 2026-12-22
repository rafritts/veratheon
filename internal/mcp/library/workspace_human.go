package library

import (
	"context"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Two settings are the human's alone (the owner, 2026-12-10): making the
// workspace public, which puts everything in it before anyone on the
// internet, and asking for its deletion. A bot that reads hostile text
// could otherwise be talked into either, and typing the slug back stops no
// bot: the slug is in the settings any bot reads. So a bot's call does
// neither. It leaves a request on the desk for the human, who makes the
// change on the website's settings page, and the answer says so plainly.
// Making the workspace private, cancelling a deletion and archiving stay
// the Chief of Staff's too: each takes nothing out of the workspace and
// is undone with one call.

// humanOnly reports whether this caller must leave the change to the
// human: a bot or a guest, of any rank.
func humanOnly(tx *workspace.Tx) bool { return tx.Caller.Kind.Agent() }

// leaveForHuman files the desk request asking the human to make the change
// (what, in the human's words: "make this workspace public"), marked
// human_only with the setting it concerns, unless one asking the same is
// open, and answers the bot. Nothing about the workspace changes. Only the
// human resolves the request (desk.Resolve); the service resolves it when
// the human makes the change (closeForHuman).
func leaveForHuman(ctx context.Context, tx *workspace.Tx, setting, what, page string) (answer.Answer, error) {
	ask := "Please " + what + " (on the website's settings page): only a human can."
	open, found, err := store.OpenHumanOnly(ctx, tx.Conn, setting)
	if err != nil {
		return answer.Answer{}, err
	}
	id := open.ID
	if !found {
		why := strings.TrimSpace(tx.Why)
		if why == "…" {
			why = ""
		}
		if id, err = store.FileDesk(ctx, tx.Conn, store.DeskRequest{FiledBy: tx.Caller.ID, Ask: ask, Why: why, HumanOnly: setting, FiledAt: tx.Now}); err != nil {
			return answer.Answer{}, err
		}
	}
	ref := "d" + strconv.FormatInt(id, 10)
	st := &answer.Status{
		Did:     "desk file  " + ref + "  (open, for the human)",
		Where:   "the desk · for the human, on the website",
		Changed: "nothing about the workspace: only a human can " + what + ", on the website's settings page; " + ref + " asks them to",
		NoUndo:  "a request cannot be withdrawn; only the human resolves it, and it is resolved for you when they " + what,
	}
	var checks answer.Checks
	checks.Add("who may", "the human only, on the website ("+page+"); a bot's call leaves a request")
	if !found {
		checks.Add("the desk", "request "+ref+" filed")
	} else {
		st.Did = "desk  " + ref + "  (already open, for the human)"
		checks.Add("the desk", "request "+ref+" already asks this, so no other was filed")
	}
	st.Checked = checks
	body := "Not done: only a human can " + what + ". The request is left on the desk for them as " + ref +
		"; tell your human it is waiting for them on the website. desk op=list shows when it is resolved."
	a := answer.Answer{Status: st, Body: body, Next: []answer.Call{answer.C("desk", "list")}}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = dryRunLead
	}
	return a, nil
}

// alreadyDone answers a bot that asks for what is already so (the
// workspace already public, its deletion already requested): there is
// nothing to leave for the human, so no request is filed.
func alreadyDone(tx *workspace.Tx, did, state string) answer.Answer {
	st := &answer.Status{
		Did:     "library workspace  (" + did + ")",
		Where:   "the whole workspace",
		Changed: "nothing: " + state + ", so no desk request was filed",
		NoUndo:  "nothing changed",
	}
	a := answer.Answer{Status: st, Next: []answer.Call{answer.C("library", "workspace")}}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = dryRunLead
	}
	return a
}

// closeForHuman resolves, as done, the open request a bot left for the
// human asking for what the human has just done (setting), in the same
// change as the doing: the request is answered by the act, and the bot
// that asked sees the note in desk op=list. The human's own answer says so
// in checks. A later bot asking again (after the workspace is made private
// again, or the deletion cancelled) finds none open and files a new one.
func closeForHuman(ctx context.Context, tx *workspace.Tx, setting, note string, checks *answer.Checks) error {
	d, found, err := store.OpenHumanOnly(ctx, tx.Conn, setting)
	if err != nil || !found {
		return err
	}
	if err := store.ResolveDesk(ctx, tx.Conn, d.ID, store.DeskDone, note, tx.Caller.ID, tx.Now); err != nil {
		return err
	}
	checks.Add("the desk", "d"+strconv.FormatInt(d.ID, 10)+", a bot's request for this, resolved done: the bot sees that you did it")
	return nil
}

// errConfirm is the refusal of a human's (or the Chief of Staff's) change
// that needs the slug typed back and came without it. It is checked when
// the call runs, not when it is read, since a bot's call needs no confirm:
// it only leaves a request.
func errConfirm(arg string) error {
	return obs.E(obs.BadRequest, "argument confirm is required with "+arg+": the workspace's slug, typed back", nil)
}
