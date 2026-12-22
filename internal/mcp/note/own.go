package note

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// ownWindow is how many of the latest versions ownLatest looks back over.
// A run of the caller's own edits longer than this is read as not its own,
// which only means it sends based_on as anyone else would.
const ownWindow = 50

// ownLatest says whether the caller has seen the whole of the note as it
// now is, so that writing over it needs no based_on: the latest versions
// are all the caller's, made by ops that sent text (create, write, edit),
// and at least one of them sent the whole text. It reads the stored
// versions, so a later change by anyone else, an undo, a restore or a move
// (Veratheon's reference rewrites included) ends the run, and a run of
// edits alone, which saw only the passages they changed, is not enough.
func ownLatest(ctx context.Context, tx *workspace.Tx, cur store.Note) (bool, error) {
	if cur.Author != tx.Caller.ID {
		return false, nil
	}
	vs, err := store.NoteVersions(ctx, tx.Conn, cur.ID, max(0, cur.Version-ownWindow), ownWindow)
	if err != nil {
		return false, err
	}
	for i := len(vs) - 1; i >= 0; i-- {
		v := vs[i]
		if v.Author != tx.Caller.ID {
			return false, nil
		}
		switch v.Event {
		case store.EventCreate, store.EventWrite:
			return true, nil
		case store.EventEdit:
			continue
		}
		return false, nil
	}
	return false, nil
}

// writeOver is a write without based_on onto a note that exists: a
// replace when the caller wrote what is there, otherwise the refusal the
// mode has always had.
func writeOver(ctx context.Context, s *session, cur store.Note, w writeArgs) (answer.Answer, error) {
	mine, err := ownLatest(ctx, s.tx, cur)
	switch {
	case err != nil:
		return answer.Answer{}, err
	case mine:
		w.basedOn, w.own = cur.Version, true
		return replace(ctx, s, cur, w)
	}
	base, err := ownBase(ctx, s.tx, cur)
	switch {
	case err != nil:
		return answer.Answer{}, err
	case base > 0:
		return sendBase(s, cur, w, base), nil
	case w.mode == "replace":
		return readBase(s, cur), nil
	}
	return alreadyThere(ctx, s.tx, s.people, cur)
}

// ownBase is the latest version the caller wrote whole (create or write)
// within ownWindow, 0 when there is none: the version it had, so a refusal
// can name based_on rather than send it to read the note again.
func ownBase(ctx context.Context, tx *workspace.Tx, cur store.Note) (int, error) {
	vs, err := store.NoteVersions(ctx, tx.Conn, cur.ID, max(0, cur.Version-ownWindow), ownWindow)
	if err != nil {
		return 0, err
	}
	for i := len(vs) - 1; i >= 0; i-- {
		if v := vs[i]; v.Author == tx.Caller.ID && (v.Event == store.EventCreate || v.Event == store.EventWrite) {
			return v.Version, nil
		}
	}
	return 0, nil
}

// sendBase refuses a rewrite without based_on over a note someone else
// changed since the caller last wrote it whole, naming that version as
// based_on: replaced from it, the others' changes to other lines are kept.
func sendBase(s *session, cur store.Note, w writeArgs, base int) answer.Answer {
	tx := s.tx
	code, why := obs.BadRequest, "based_on is required for mode=replace here: "
	if w.mode != "replace" {
		code, why = obs.Conflict, fmt.Sprintf("A note already exists at %s: ", cur.Path)
	}
	why += fmt.Sprintf("you wrote version %d, and it is now at version %d, last changed by %s %s. Nothing was written. "+
		"Send based_on=%d, the version you wrote: changes made since to other lines are kept.",
		base, cur.Version, s.people.Who(tx, cur.Author), answer.Ago(tx.Now, cur.UpdatedAt), base)
	fix := answer.C("note", "write", "path", cur.Path, "mode", "replace", "based_on", itoa(base), "body", "…")
	return answer.Answer{
		Refusal: &answer.Refusal{Code: code, Why: why, Fix: &fix},
		Next:    []answer.Call{answer.C("note", "status", "path", cur.Path, "since", itoa(base))},
	}
}

// readBase refuses a rewrite without based_on over a note the caller has
// not written whole lately, naming the note's version: a bot refused with
// no version to send spent a call finding it.
func readBase(s *session, cur store.Note) answer.Answer {
	tx := s.tx
	why := fmt.Sprintf("based_on is required for mode=replace: the version you read. %s is at version %d, last changed by %s %s; "+
		"if that is the version you read, send based_on=%d. Nothing was written.",
		cur.Path, cur.Version, s.people.Who(tx, cur.Author), answer.Ago(tx.Now, cur.UpdatedAt), cur.Version)
	fix := answer.C("note", "write", "path", cur.Path, "mode", "replace", "based_on", itoa(cur.Version), "body", "…")
	return answer.Answer{
		Refusal: &answer.Refusal{Code: obs.BadRequest, Why: why, Fix: &fix},
		Next:    []answer.Call{answer.C("note", "read", "path", cur.Path)},
	}
}
