package refs

import (
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Hint is what a writer is told beside a reference that names nothing: the
// nearest existing name, or for the bare name of the issues or queues area,
// the forms that do link. A bot wrote #issues for the issue list and was
// told only that it names nothing. An area is not a thing a reference
// names, and a table may be called issues, so the bare name is not made a
// link; it is explained. "" when there is nothing to add.
func (t Target) Hint() string {
	if t.What != Missing {
		return ""
	}
	if t.Ref.Sigil == '#' && t.Ref.From == 0 && t.Ref.Version == 0 {
		switch strings.ToLower(strings.TrimSuffix(t.Ref.Name, "/")) {
		case store.AreaIssues:
			return "an issue is linked as #issues/<n>; the issue list is not"
		case store.AreaQueues:
			return "a queue is linked as #queues/<name> and an item as #queues/<name>/<n>; the queue list is not"
		}
	}
	if len(t.Nearest) > 0 {
		return "nearest: " + t.Nearest[0]
	}
	return ""
}
