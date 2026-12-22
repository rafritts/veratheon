package plans

import (
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
)

// Gate says whether an op may run in the account's state, as ARCHITECTURE.md
// section 9's table has it:
//
//	active     everything
//	past_due   the human: everything; bots: everything during the grace
//	           period, then reads only
//	cancelled  no op for anyone; the download is not an op and still works
//	deleting   no op for anyone but the few that must work then (reading
//	           the workspace's settings, the briefing and the overview,
//	           cancelling the deletion: whileDeleting); the download still works until the purge
//
// Being over a cap is not a state here: each cap refuses what would exceed
// it where it is enforced.
func (b *Book) Gate(a Answer, mutates, human, whileDeleting bool) error {
	if !a.Known {
		return nil
	}
	switch a.Status {
	case supabase.StatusDeleting:
		if whileDeleting {
			return nil
		}
		return DeletingError(a.DeleteRequestedAt)
	case supabase.StatusCancelled:
		return obs.E(obs.WorkspaceCancelled, "workspace plan cancelled", nil)
	case supabase.StatusPastDue:
		if mutates && !human && b.BotsReadOnly(a) {
			return obs.E(obs.PaymentOverdue, "payment overdue past its grace period", nil)
		}
	}
	return nil
}

// BotsReadOnly reports whether payment has been failing for longer than
// the grace period. A past_due status with no time recorded counts as
// within the grace period: a change refused wrongly costs the customer more
// than one allowed a little long.
func (b *Book) BotsReadOnly(a Answer) bool {
	return a.Known && a.Status == supabase.StatusPastDue && a.PastDueSince != nil &&
		b.cfg.Now().Sub(*a.PastDueSince) > b.cfg.PastDueGrace
}

// PastDueGrace is the configured grace period.
func (b *Book) PastDueGrace() time.Duration { return b.cfg.PastDueGrace }

// DeletionGrace is how long a requested deletion can be cancelled: the
// same 30 days as Supabase's deletion_grace().
const DeletionGrace = 30 * 24 * time.Hour

// DeletingError is the refusal of an op while the workspace's deletion is
// requested; requested is when, nil when not known. The gate here refuses
// from this machine's answer, which can be minutes old; the write itself
// refuses from the file's own mark (workspace.deletingRefusal), so no
// machine changes a workspace once its deletion is in the file.
func DeletingError(requested *time.Time) error {
	return obs.E(obs.WorkspaceDeleting, "workspace deletion requested", deletingSaid{requested})
}

// deletingSaid is the refusal while deletion is requested: since when, when
// it takes effect, and how it is kept.
type deletingSaid struct{ requested *time.Time }

func (d deletingSaid) Error() string { return "workspace deleting" }

func (d deletingSaid) Say() string {
	when := ""
	if d.requested != nil {
		at := d.requested.UTC()
		when = " at " + at.Format("2006-01-02 15:04 UTC") + "; it is deleted for good at " +
			at.Add(DeletionGrace).Format("2006-01-02 15:04 UTC") + ", and until then"
	} else {
		when = ", and until it is deleted"
	}
	return "The human asked for this workspace to be deleted" + when + " it is not served. Nothing was changed." +
		" A Chief of Staff can keep it with library op=workspace delete=false, or the human can on the workspace's settings page."
}
