package retention

import (
	"context"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

// Keep is how long each kind of copy is kept (VERATHEON_APP.md section 7,
// "Layout in Tigris").
var Keep = map[storage.HistoryKind]time.Duration{
	storage.Hourly: 48 * time.Hour,
	storage.Daily:  30 * 24 * time.Hour,
	storage.Marked: 30 * 24 * time.Hour,
}

// Pruned is what one PruneAll did.
type Pruned struct {
	Workspaces int // workspaces with at least one retained copy
	Deleted    int
}

// PruneAll deletes every workspace's retained copies that are older than
// Keep at now. Age is taken from the key, which is when the copy was made.
//
// Two things are never deleted. A workspace's newest copy stays whatever its
// age, so a workspace not written for longer than Keep still has one to go
// back to. And nothing is deleted unless every kind was listed: a listing
// that failed could have hidden the newest copy, and an old copy would then
// look like the last one standing.
func PruneAll(ctx context.Context, store storage.ObjectStore, now time.Time) (Pruned, error) {
	byWorkspace := map[string][]Copy{}
	for _, kind := range Kinds {
		root := "history/" + string(kind) + "/"
		objs, err := store.List(ctx, root)
		if err != nil {
			return Pruned{}, err
		}
		for _, o := range objs {
			ws, _, ok := strings.Cut(strings.TrimPrefix(o.Key, root), "/")
			if !ok || ws == "" {
				continue
			}
			at, ok := parseKeyTime(storage.HistoryPrefix(kind, ws), o.Key)
			if !ok {
				continue
			}
			byWorkspace[ws] = append(byWorkspace[ws], Copy{Key: o.Key, Kind: kind, At: at, Size: o.Size, ETag: o.ETag})
		}
	}
	rep := Pruned{Workspaces: len(byWorkspace)}
	for ws, copies := range byWorkspace {
		for _, c := range expired(copies, now) {
			if err := store.Delete(ctx, c.Key); err != nil {
				return rep, err
			}
			rep.Deleted++
			obs.Event(ctx, "retained_copy_pruned", "workspace", ws, "kind", string(c.Kind),
				"made", c.At.Format(time.RFC3339), "age_hours", int(now.Sub(c.At).Hours()))
		}
	}
	return rep, nil
}

// expired is the copies past their Keep, leaving out the newest copy of
// the workspace, of any kind.
func expired(copies []Copy, now time.Time) []Copy {
	var newest time.Time
	for _, c := range copies {
		if c.At.After(newest) {
			newest = c.At
		}
	}
	var out []Copy
	for _, c := range copies {
		if c.At.Equal(newest) || now.Sub(c.At) <= Keep[c.Kind] {
			continue
		}
		out = append(out, c)
	}
	return out
}
