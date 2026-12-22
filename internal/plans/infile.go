package plans

import (
	"fmt"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/supabase"
)

// What the workspace file says of the caps, for a bot reading its own
// workspace: the limits page and watch op=health both say it, from the
// plan's last answer the file keeps, so they cannot disagree.

// inForce are the caps the answer holds the workspace to, and whether it
// names any: the plan's, or the service's caps for a workspace with no plan.
func (a Answer) inForce() (supabase.Caps, bool) {
	switch {
	case a.Caps != nil:
		return *a.Caps, true
	case a.NoPlanCaps != nil:
		return *a.NoPlanCaps, true
	}
	return supabase.Caps{}, false
}

// InFile is the heading line: which plan, as of when, or that the file has
// not heard from the plan yet.
func (a Answer) InFile() string {
	at := a.CheckedAt.UTC().Format("2006-01-02 15:04 UTC")
	_, any := a.inForce()
	switch {
	case !a.Known:
		return "the plan's caps are not known to this file yet: no answer about the plan has reached it; your human sees them on the usage page"
	case a.Plan == "" && !any:
		return "this workspace has no plan, and the service holds a workspace with no plan to no caps (as of " + at + ")"
	case a.Plan == "":
		return "this workspace has no plan; it is held to the service's caps for a workspace with no plan, as of " + at
	case !any:
		return fmt.Sprintf("plan %q, as of %s, sets no caps", a.Plan, at)
	}
	return fmt.Sprintf("plan %q, as of %s", a.Plan, at)
}

// CapLines are one line per cap, "the workspace file: 1.0 GB", or none
// when the answer names no caps.
func (a Answer) CapLines(size func(int64) string) []string {
	caps, ok := a.inForce()
	if !ok {
		return nil
	}
	out := make([]string, 0, len(Table))
	for _, c := range Table {
		v := c.Of(caps)
		switch {
		case v == 0 && c.Name == BlobBytes && a.Caps != nil:
			out = append(out, c.Noun+": none: this plan holds no docs")
		case v <= 0:
			out = append(out, c.Noun+": no cap")
		case c.Unit == "bytes":
			out = append(out, c.Noun+": "+size(v))
		default:
			out = append(out, fmt.Sprintf("%s: %d", c.Noun, v))
		}
	}
	return out
}

// FileCap is the cap on the workspace file the answer names: limit 0 is
// none; known is false when the file has not heard from the plan.
func (a Answer) FileCap() (limit int64, at time.Time, known bool) {
	if !a.Known {
		return 0, time.Time{}, false
	}
	caps, _ := a.inForce()
	return caps.MaxFileBytes, a.CheckedAt, true
}
