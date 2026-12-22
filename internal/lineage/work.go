package lineage

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// gone is the detail of work a link names that is no longer in the file.
// A link outlives what it names: it is never refused or failed for it.
const gone = "no longer exists"

// showWork shows an issue, a queue or a queue item named as a source, by
// the reference find prints for it. Each is read under its folder's
// Grant: issues/ for an issue, queues/<name>/ for a queue and its items.
func showWork(ctx context.Context, conn *sql.Conn, s Shown, can Visible) (Shown, error) {
	th := s.Thing
	var queue string
	switch th.Kind {
	case "issue":
		id, err := strconv.ParseInt(th.Key, 10, 64)
		if err != nil {
			return s, obs.E(obs.Internal, "a link names an issue by a bad id", err)
		}
		s.Name = store.FolderIssue + th.Key
		i, err := store.IssueByID(ctx, conn, id)
		switch {
		case obs.CodeOf(err) == obs.NotFound:
			s.Detail, s.Removed = gone, true
		case err != nil:
			return s, err
		default:
			s.Detail = i.Status
		}
		return hide(s, can, "folder", store.FolderIssue)
	case "queue":
		q, err := store.QueueByName(ctx, conn, th.Key)
		switch {
		case obs.CodeOf(err) == obs.NotFound:
			queue, s.Name, s.Detail, s.Removed = th.Key, store.FolderQueue+th.Key, gone, true
		case err != nil:
			return s, err
		default:
			queue, s.Name = q.Name, store.FolderQueue+q.Name
			if !q.RemovedAt.IsZero() {
				s.Detail, s.Removed = "removed", true
			}
		}
	case "item":
		id, err := strconv.ParseInt(th.Key, 10, 64)
		if err != nil {
			return s, obs.E(obs.Internal, "a link names a queue item by a bad id", err)
		}
		it, err := store.QueueItemByID(ctx, conn, id)
		switch {
		case obs.CodeOf(err) == obs.NotFound:
			// An item a queue's removal took with it.
			s.Name, s.Detail, s.Removed = "item "+th.Key, gone, true
			return hide(s, can, "folder", store.FolderQueue)
		case err != nil:
			return s, err
		}
		queue, s.Name, s.Detail = it.Queue, store.FolderQueue+it.Queue+"/"+th.Key, it.State
	}
	return hide(s, can, "folder", store.FolderQueue+queue+"/")
}
