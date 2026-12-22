package retention

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

// Kinds is every retained-copy prefix, in the order they are searched.
var Kinds = []storage.HistoryKind{storage.Hourly, storage.Daily, storage.Marked}

// Copy is one retained copy, as the restore page shows it.
type Copy struct {
	Key  string
	Kind storage.HistoryKind
	At   time.Time // when the copy was made, from its key
	Size int64
	ETag string
}

const keyTime = "20060102T150405Z"

// List returns a workspace's retained copies, newest first. Keys that do not
// parse as copies are left out: nothing but the checkout and Restore writes
// under these prefixes.
func List(ctx context.Context, store storage.ObjectStore, workspaceID string) ([]Copy, error) {
	var out []Copy
	for _, kind := range Kinds {
		prefix := storage.HistoryPrefix(kind, workspaceID)
		objs, err := store.List(ctx, prefix)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			at, ok := parseKeyTime(prefix, o.Key)
			if !ok {
				continue
			}
			out = append(out, Copy{Key: o.Key, Kind: kind, At: at, Size: o.Size, ETag: o.ETag})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out, nil
}

func parseKeyTime(prefix, key string) (time.Time, bool) {
	name, ok := strings.CutPrefix(key, prefix)
	if !ok || strings.Contains(name, "/") {
		return time.Time{}, false
	}
	name, ok = strings.CutSuffix(name, ".sqlite")
	if !ok {
		return time.Time{}, false
	}
	at, err := time.Parse(keyTime, name)
	if err != nil {
		return time.Time{}, false
	}
	return at, true
}

// copyOf says which kind of retained copy of workspaceID key is, if any. It
// is what stops a restore from being pointed at another workspace's file.
func copyOf(workspaceID, key string) (storage.HistoryKind, bool) {
	for _, kind := range Kinds {
		if _, ok := parseKeyTime(storage.HistoryPrefix(kind, workspaceID), key); ok {
			return kind, true
		}
	}
	return "", false
}
