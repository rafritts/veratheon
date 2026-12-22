package record

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/retention"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A dropped table comes back from the marked copy of the file the checkout
// kept just before the drop (section 7: the copy is of the file as it was,
// made before the upload that carries the drop). The copy is fetched into
// a scratch file, checked like any download, opened read-only, and the
// table is read out of it into the live file. This happens inside the
// write, which holds the lock; a copy is the size of the workspace file,
// fetched once per run of the write.

// markedAfter is how long after a drop its marked copy may be stamped: the
// copy is made once the group's writes are applied, before the upload.
const markedAfter = 2 * time.Minute

type dropped struct {
	objects storage.ObjectStore
	table   string
	copy    *sql.DB
}

func (s *session) recoverDropped(ctx context.Context, rc recoverArgs, d *dropped) (answer.Answer, error) {
	drop, found, err := store.LastDrop(ctx, s.tx.Conn, rc.table)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound,
			Why: "There is no table " + rc.table + ", and no drop of one is recorded. Nothing was changed."}}, nil
	}
	if rc.at.After(drop.At) {
		return refuseRecover(fmt.Sprintf("%s was dropped at %s, before the time asked for; ask for a time before the drop", rc.table, when(drop.At))), nil
	}
	if d.objects == nil {
		return refuseRecover("retained copies cannot be reached from this door; the human can restore the marked copy kept before the drop at " +
			when(drop.At) + " from the web"), nil
	}
	copies, err := retention.List(ctx, d.objects, s.tx.WorkspaceID)
	if err != nil {
		return answer.Answer{}, err
	}
	var pick *retention.Copy
	for i := range copies {
		c := copies[i]
		if c.Kind == storage.Marked && !c.At.Before(drop.At.Add(-2*time.Second)) && c.At.Before(drop.At.Add(markedAfter)) {
			if pick == nil || c.At.Before(pick.At) {
				pick = &c
			}
		}
	}
	if pick == nil {
		return refuseRecover("no marked copy from the drop at " + when(drop.At) + " is kept any more; the human can restore an older retained copy from the web"), nil
	}
	path, err := fetchCopy(ctx, d.objects, pick.Key)
	if err != nil {
		return answer.Answer{}, err
	}
	defer os.Remove(path)
	if err := sqlite.Verify(path); err != nil {
		return refuseRecover("the marked copy " + pick.Key + " failed its integrity check"), nil
	}
	db, err := sqlite.OpenRead(path)
	if err != nil {
		return answer.Answer{}, err
	}
	defer db.Close()
	d.table, d.copy = rc.table, db
	// Row changes between at and the drop are taken back on the copy.
	changes, tooMany, err := s.changesSince(ctx, rc.table, rc.at, drop.At)
	if err != nil || tooMany != nil {
		return refuseRecover(deref(tooMany)), err
	}
	if len(changes) > 0 {
		if why, err := s.rewindable(ctx, rc.table, rc.at, drop.At); err != nil || why != "" {
			return refuseRecover(why), err
		}
	}
	if ref := s.mayCreate(ctx, rc.table); ref != nil {
		return answer.Answer{Refusal: ref}, nil
	}
	ex, ref, err := s.buildCopy(ctx, d, rc.table, changes)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	if s.tx.DryRun {
		return answer.Answer{Body: fmt.Sprintf("dry run: nothing was changed. %s would come back from the marked copy %s with %s, as it was at %s.",
			rc.table, pick.Key, plural(int(ex.rows), "row"), when(rc.at))}, nil
	}
	if err := s.keepChange(ctx, ex, change{kind: store.ChangeRecover, op: "recover",
		statement: "recover dropped " + rc.table + " as of " + store.FormatTime(rc.at) + " from " + pick.Key}); err != nil {
		return answer.Answer{}, err
	}
	taken := "the copy is from just before the drop"
	if len(changes) > 0 {
		taken = plural(len(changes), "recorded change") + " between then and the drop taken back"
	}
	return s.recoverAnswer(ctx, ex, "library recover  dropped table "+rc.table+" as of "+when(rc.at),
		fmt.Sprintf("%s is back: %s, from the marked copy %s; you are its custodian, and Grants on it must be made again", rc.table, plural(int(ex.rows), "row"), pick.Key),
		[][2]string{{"marked copy", "integrity checked; " + taken}}, rc.table)
}

// fetchCopy downloads a retained copy to a scratch file.
func fetchCopy(ctx context.Context, objects storage.ObjectStore, key string) (string, error) {
	f, err := os.CreateTemp("", "vth-recover-*.sqlite")
	if err != nil {
		return "", obs.E(obs.Internal, "make a scratch file for a retained copy", err)
	}
	if _, _, err := objects.Get(ctx, key, "", f); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", obs.E(obs.Internal, "write a retained copy", err)
	}
	return f.Name(), nil
}
