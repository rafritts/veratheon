package comment

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// itemNow is a note or a doc as a comment anchored on it needs it now: its
// text (a doc's extracted text), version and last change. found is false
// when nothing live is at the path.
type itemNow struct {
	id      int64
	text    string
	version int
	author  string
	at      time.Time
	summary string // "4 lines" for a note, "application/pdf, 12 KB" for a doc
}

func readItem(ctx context.Context, conn *sql.Conn, kind, path string) (itemNow, bool, error) {
	if kind == OnDoc {
		d, err := store.DocByPath(ctx, conn, path)
		if obs.CodeOf(err) == obs.NotFound {
			return itemNow{}, false, nil
		}
		if err != nil {
			return itemNow{}, false, err
		}
		return itemNow{id: d.ID, text: d.Text, version: d.Version, author: d.Author, at: d.UpdatedAt, summary: d.Type}, true, nil
	}
	n, err := store.NoteByPath(ctx, conn, path)
	if obs.CodeOf(err) == obs.NotFound {
		return itemNow{}, false, nil
	}
	if err != nil {
		return itemNow{}, false, err
	}
	return itemNow{id: n.ID, text: n.Body, version: n.Version, author: n.Author, at: n.UpdatedAt}, true, nil
}

// authorOf is who wrote one version of a note or doc, "" when it is gone.
func authorOf(ctx context.Context, conn *sql.Conn, kind string, id int64, version int) (string, error) {
	if kind == OnDoc {
		d, err := store.DocVersion(ctx, conn, id, version)
		if obs.CodeOf(err) == obs.NotFound {
			return "", nil
		}
		return d.Author, err
	}
	n, err := store.NoteVersion(ctx, conn, id, version)
	if obs.CodeOf(err) == obs.NotFound {
		return "", nil
	}
	return n.Author, err
}
