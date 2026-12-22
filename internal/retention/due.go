// Package retention is the retained copies of a workspace file: when they
// are due, listing them, restoring one, expiring them where the store has no
// lifecycle rules, and recovering from a damaged file. See VERATHEON_APP.md
// section 7, "Retained copies and restore", and section 8, "Damaged file".
package retention

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

// Meta reads and writes Veratheon's key/value table inside a workspace file.
// Wire it to store.MetaGet and store.MetaSet.
type Meta struct {
	Get func(ctx context.Context, conn *sql.Conn, key string) (string, bool, error)
	Set func(ctx context.Context, conn *sql.Conn, key, value string) error
}

// How often each scheduled copy is made. Marked copies are asked for by a
// write, never by the clock.
var every = map[storage.HistoryKind]time.Duration{
	storage.Hourly: time.Hour,
	storage.Daily:  24 * time.Hour,
}

func askedKey(kind storage.HistoryKind) string { return "retention." + string(kind) + "_asked_at" }

// CopiesDue returns a function for checkout.Hooks.CopiesDue. A copy is due
// when the last time one was asked for is more than its interval ago, or was
// never. The time is recorded in the file, so it travels with the upload and
// is redone with it when the upload is refused.
//
// The copies due are of the file the group produces, made once its upload
// is accepted, so a brand-new workspace gets its first copies with its first
// write. The time is recorded before the copy is made: a copy that then
// fails is not asked for again until the next interval.
func CopiesDue(meta Meta) func(ctx context.Context, conn *sql.Conn, now time.Time) ([]storage.HistoryKind, error) {
	return func(ctx context.Context, conn *sql.Conn, now time.Time) ([]storage.HistoryKind, error) {
		var due []storage.HistoryKind
		for _, kind := range []storage.HistoryKind{storage.Hourly, storage.Daily} {
			v, ok, err := meta.Get(ctx, conn, askedKey(kind))
			if err != nil {
				return nil, obs.E(obs.CodeOf(err), "read when a retained copy was last asked for", err)
			}
			if ok {
				last, perr := time.Parse(time.RFC3339Nano, v)
				// An unreadable time is treated as never: one extra copy
				// is cheaper than none.
				if perr == nil && now.Sub(last) <= every[kind] {
					continue
				}
			}
			if err := meta.Set(ctx, conn, askedKey(kind), now.UTC().Format(time.RFC3339Nano)); err != nil {
				return nil, obs.E(obs.CodeOf(err), "record when a retained copy was asked for", err)
			}
			due = append(due, kind)
		}
		return due, nil
	}
}
