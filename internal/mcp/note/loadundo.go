package note

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// note op=undo load=<id> takes back a whole note op=load in one change:
// every note it filed is removed, as a new version of each. Like the undo
// of one note's creation, it is refused while anyone has changed any of
// them since, and then it names them; it is all or nothing, as the load
// was.

func buildUndoLoad(args verb.Args) (verb.Work, error) {
	id, err := args.Int("load", 0)
	if err != nil {
		return verb.Work{}, err
	}
	if id < 1 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument load must be the id from a note op=load's undo line", nil)
	}
	declare, err := declareFrom(args)
	if err != nil {
		return verb.Work{}, err
	}
	return verb.Work{Target: fmt.Sprintf("note load %d", id), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runUndoLoad(ctx, tx, int64(id), declare)
	}}, nil
}

func runUndoLoad(ctx context.Context, tx *workspace.Tx, id int64, declare string) (answer.Answer, error) {
	s, err := newSession(ctx, tx, declare, retry{op: "undo", pairs: []string{"load", itoa(int(id))}})
	if err != nil {
		return answer.Answer{}, err
	}
	ld, err := store.NoteLoadByID(ctx, tx.Conn, id)
	if obs.CodeOf(err) == obs.NotFound {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound,
			Why: fmt.Sprintf("There is no note load %d. The id is on the undo line of the load's answer.", id)}}, nil
	}
	if err != nil {
		return answer.Answer{}, err
	}
	if ld.Undone {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Why: fmt.Sprintf(
			"Note load %d was already taken back by %s %s. Nothing was changed.", id, s.people.Who(tx, ld.UndoneBy), answer.Ago(tx.Now, ld.UndoneAt))}}, nil
	}
	if ld.PrincipalID != tx.Caller.ID && !librarianOrAbove(tx.Caller.Rank) {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.RankRequired, Missing: "rank librarian or above, to undo another bot's load",
			Why: fmt.Sprintf("Note load %d was made by %s. A bot takes back its own loads; the librarian and above take back anyone's. Nothing was changed.",
				id, s.people.Name(ld.PrincipalID))}}, nil
	}
	noteIDs, err := store.NoteLoadNotes(ctx, tx.Conn, id)
	if err != nil {
		return answer.Answer{}, err
	}
	var notes []store.Note
	var moved []string
	for _, nid := range noteIDs {
		n, err := store.NoteByID(ctx, tx.Conn, nid)
		if err != nil {
			return answer.Answer{}, err
		}
		if n.Version != 1 {
			moved = append(moved, fmt.Sprintf("%s (version %d, last by %s)", n.Path, n.Version, s.people.Who(tx, n.Author)))
			continue
		}
		if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Write, grants.Item(n.Path)); err != nil || r != nil {
			return answer.Answer{Refusal: r}, err
		}
		notes = append(notes, n)
	}
	if len(moved) > 0 {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Why: fmt.Sprintf(
			"%s of note load %d changed since it was filed, so the load cannot be taken back whole. Nothing was changed. "+
				"Take back the others one at a time with note op=undo path=…, or leave the load.", answer.Count(len(moved), "note"), id)},
			Body: "changed since: " + examples(moved)}, nil
	}
	folders := map[string]int{}
	var order []string
	for _, n := range notes {
		next := n
		next.Removed, next.Author, next.Event, next.Why = true, tx.Caller.ID, store.EventUndo, tx.Why
		saved, err := store.SetNoteState(ctx, tx.Conn, next, n.Version, tx.Now)
		if err != nil {
			return answer.Answer{}, err
		}
		before := n
		if err := s.recordConvention(ctx, &before, saved); err != nil {
			return answer.Answer{}, err
		}
		f := itempath.FolderOf(n.Path)
		if _, ok := folders[f]; !ok {
			order = append(order, f)
		}
		folders[f]++
	}
	if err := store.MarkNoteLoadUndone(ctx, tx.Conn, id, tx.Caller.ID, tx.Now); err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsChanged: int64(len(notes))})
	st := &answer.Status{
		Did:   fmt.Sprintf("note undo  load %d  (%s removed)", id, answer.Count(len(notes), "note")),
		Where: "folders: " + folderList(folders, order),
		Changed: fmt.Sprintf("took back note load %d by %s %s · every note it filed hidden from reads, lists and references; every version is kept",
			id, s.people.Who(tx, ld.PrincipalID), answer.Ago(tx.Now, ld.At)),
		NoUndo: "a load taken back is not filed again by undo: send the same file to note op=load again (its paths are free, and every check runs afresh), or bring back one note with note op=restore",
	}
	st.Checked.Add("notes", fmt.Sprintf("all %d still as the load filed them", len(notes)))
	st.Checked.Add("Rules", "none checked: a removal stores nothing new")
	a := answer.Answer{Status: st, Body: folderBody(folders, order)}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = strings.TrimSpace(dryRunLead + "\n\n" + a.Body)
	}
	return a, nil
}

func librarianOrAbove(r store.Rank) bool {
	switch r {
	case store.RankLibrarian, store.RankChiefOfStaff, store.RankHuman:
		return true
	}
	return false
}
