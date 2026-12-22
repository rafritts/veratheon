package record

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// library op=recover brings a table, or one row, back as it was at a time
// without restoring the whole workspace (VERATHEON_APP.md "History of
// data"). A table that exists is rebuilt from row history, into a new
// table beside it or, confirmed, in place; a row is put back from row
// history; a dropped table comes back from the marked copy kept just
// before the drop, which is fetched from the store into a scratch file
// inside the write. Changes made in place are kept as changes of the
// caller's, in row history, so they can be undone.

// RecoverOp is library op=recover. objects is where retained copies are;
// without it a dropped table cannot be recovered and the answer says so.
func RecoverOp(objects storage.ObjectStore) verb.Op {
	return verb.Op{
		Name: "recover",
		Summary: "Bring a table back as it was at a time, from row history, into a new table (or in place, confirmed); row= brings one row back; " +
			"a dropped table comes back from the marked copy kept before the drop. Nothing is restored workspace-wide.",
		Mutates:       true,
		NotForSupport: true,
		Rank:          string(store.RankLibrarian),
		Args: []verb.Arg{
			{Name: "table", Type: verb.String, Required: true, Summary: "The table."},
			{Name: "at", Type: verb.String, Required: true, Summary: "The time to go back to: 2026-11-26T09:00:00Z.", Example: "2026-11-26T09:00:00Z"},
			{Name: "row", Type: verb.String, Summary: "One row only: its key, or col=value pairs."},
			{Name: "in_place", Type: verb.Boolean, Summary: "Rebuild the table itself rather than a new one; needs confirm."},
			{Name: "confirm", Type: verb.String, Summary: "The code an in-place preview gave."},
		},
		Build: func(args verb.Args) (verb.Work, error) {
			var rc recoverArgs
			var err error
			if rc.table, err = args.Need("table"); err != nil {
				return verb.Work{}, err
			}
			rc.table = strings.TrimSpace(rc.table)
			at, err := args.Need("at")
			if err != nil {
				return verb.Work{}, err
			}
			var ok bool
			if rc.at, ok = parseTime(at); !ok {
				return verb.Work{}, obs.E(obs.BadRequest, "argument at must be a time such as 2026-11-26T09:00:00Z", nil)
			}
			if rc.row, err = args.String("row"); err != nil {
				return verb.Work{}, err
			}
			rc.row = strings.TrimSpace(rc.row)
			if rc.inPlace, err = args.Bool("in_place"); err != nil {
				return verb.Work{}, err
			}
			if rc.confirm, err = args.String("confirm"); err != nil {
				return verb.Work{}, err
			}
			d := &dropped{objects: objects}
			return verb.Work{Target: rc.table, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
				return runRecover(ctx, tx, rc, d)
			}}, nil
		},
	}
}

type recoverArgs struct {
	table, row, confirm string
	at                  time.Time
	inPlace             bool
}

func parseTime(s string) (time.Time, bool) {
	for _, l := range sinceLayouts {
		if t, err := time.Parse(l, strings.TrimSpace(s)); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func runRecover(ctx context.Context, tx *workspace.Tx, rc recoverArgs, d *dropped) (answer.Answer, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	if !s.librarianOrAbove() {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.RankRequired, Missing: "rank librarian or above, for library op=recover",
			Why: "Recovering a table is the librarian's. A bot takes back its own change with record op=undo. Nothing was changed."}}, nil
	}
	if rc.at.After(tx.Now) {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Why: "at is in the future. Nothing was changed."}}, nil
	}
	tx.MarkOverride()
	give, err := holdHistory(ctx, func() (int64, error) {
		return store.HistoryBytesSince(ctx, tx.Conn, rc.table, rc.at, maxRewind+1)
	})
	if obs.CodeOf(err) == obs.TooLarge {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.TooLarge,
			Why: rc.table + " has more row history since then than one machine can hold to recover it. " + historyTooLarge}}, nil
	}
	if err != nil {
		return answer.Answer{}, err
	}
	defer give()
	exists, err := store.TableExists(ctx, tx.Conn, rc.table)
	if err != nil {
		return answer.Answer{}, err
	}
	switch {
	case !exists && rc.row != "":
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound,
			Why: "There is no table " + rc.table + " to put a row back into. Recover the table first, without row=. Nothing was changed."}}, nil
	case !exists:
		return s.recoverDropped(ctx, rc, d)
	case rc.row != "":
		return s.recoverRow(ctx, rc)
	case rc.inPlace:
		return s.recoverInPlace(ctx, rc)
	}
	return s.recoverCopy(ctx, rc)
}

// recoveredName is where a table rebuilt beside the original goes.
func recoveredName(table string, at time.Time) string {
	return table + "_recovered_" + at.UTC().Format("20060102_150405")
}

func refuseRecover(why string) answer.Answer {
	return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Why: "Cannot recover: " + why + ". Nothing was changed."}}
}

// recoverAnswer is the status block of a recovery.
func (s *session) recoverAnswer(ctx context.Context, ex *execution, did, changed string, checked [][2]string, table string) (answer.Answer, error) {
	where, err := s.where(ctx, table)
	if err != nil {
		return answer.Answer{}, err
	}
	st := &answer.Status{Did: did, Where: where, Changed: changed}
	for _, c := range checked {
		st.Checked.Add(c[0], c[1])
	}
	st.Checked.Add("Rules", "not checked: a recovery brings rows back as they were then")
	s.undoLine(ex, st)
	return answer.Answer{Status: st, Next: []answer.Call{
		answer.C("record", "describe", "table", table), answer.C("record", "history", "table", table)}}, nil
}

// recoverCopy rebuilds the table as of at into a new table beside it, with
// the caller as custodian, leaving the original as it is.
func (s *session) recoverCopy(ctx context.Context, rc recoverArgs) (answer.Answer, error) {
	why, err := s.rewindable(ctx, rc.table, rc.at, time.Time{})
	if err != nil || why != "" {
		return refuseRecover(why), err
	}
	changes, tooMany, err := s.changesSince(ctx, rc.table, rc.at, time.Time{})
	if err != nil || tooMany != nil {
		return refuseRecover(deref(tooMany)), err
	}
	name := recoveredName(rc.table, rc.at)
	if ref := s.mayCreate(ctx, name); ref != nil {
		return answer.Answer{Refusal: ref}, nil
	}
	ex, ref, err := s.buildCopy(ctx, liveSource{s: s, table: rc.table}, name, changes)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	ex.reads[rc.table] = true
	if s.tx.DryRun {
		return answer.Answer{Body: fmt.Sprintf("dry run: nothing was changed. %s would be rebuilt as of %s into a new table %s: "+
			"%s, with %s since then taken back.", rc.table, when(rc.at), name, plural(int(ex.rows), "row"), plural(len(changes), "recorded change"))}, nil
	}
	if err := s.keepChange(ctx, ex, change{kind: store.ChangeRecover, op: "recover",
		statement: "recover " + rc.table + " as of " + store.FormatTime(rc.at) + " into " + name}); err != nil {
		return answer.Answer{}, err
	}
	return s.recoverAnswer(ctx, ex, "library recover  "+rc.table+" as of "+when(rc.at)+" into "+name,
		fmt.Sprintf("new table %s: %s, as %s was at %s (%s since then taken back); %s itself is unchanged",
			name, plural(int(ex.rows), "row"), rc.table, when(rc.at), plural(len(changes), "recorded change"), rc.table),
		[][2]string{{"row history", "complete from then to now: no change of shape, history on"}}, name)
}

func (s *session) mayCreate(ctx context.Context, name string) *answer.Refusal {
	if exists, _ := store.TableExists(ctx, s.tx.Conn, name); exists {
		return &answer.Refusal{Code: obs.Conflict, Why: "A table named " + name + " already exists: an earlier recovery to the same time. " +
			"Look at it, or drop it first. Nothing was changed."}
	}
	if !s.access.CanCreate(name) {
		return &answer.Refusal{Code: obs.NoWriteGrant, Why: name + " falls under no area you can create tables in. Nothing was changed."}
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
