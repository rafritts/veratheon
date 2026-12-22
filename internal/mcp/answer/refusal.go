package answer

import (
	"errors"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Refusal is a call that was not carried out. It always says why in one
// sentence and, wherever one exists, gives the exact call that would work.
type Refusal struct {
	Code obs.Code
	// Why is one plain sentence in the bot's terms. When empty, the
	// standard sentence for the code is used.
	Why string
	// Missing names what stood in the way: the Grant that is missing
	// ("write on finance/reports/"), or the Rule that was broken.
	Missing string
	// Fix is the call that would have worked, or the desk call that asks
	// for the Grant. Nil only when nothing the caller can send would help.
	Fix *Call
	// Closest are near-misses for a name that was not found.
	Closest []string
	// Have is what the caller does hold on the thing and through what, for
	// a missing Grant: "read, through group cs-reps".
	Have string
	// Custodian is who answers for the thing, for a missing Grant.
	Custodian string
	// Ask says in plain words how to ask for what is missing, when no call
	// that does it exists yet. A refusal never prints a call that would
	// fail today.
	Ask string
	// Resend is the fix said in words, for a fix that is the caller's own
	// call sent again with one thing changed: no Call can show it without
	// repeating every argument.
	Resend string
}

// Refuse makes the refusal for an error, using the standard sentence for
// its code, or the error's own sentence when it carries one (Sayer). Verbs
// add Missing, Fix and Closest where they know them.
func Refuse(err error) *Refusal {
	r := &Refusal{Code: obs.CodeOf(err)}
	if c, ok := Redirected(err); ok {
		r.Fix = &c
	}
	var s Sayer
	if errors.As(err, &s) {
		r.Why = s.Say()
	}
	// An argument found malformed only once the workspace is open (a time
	// read against the file's clock) is said in the same words as one
	// Build refused: those messages name the argument and its form, and
	// never a value.
	var e *obs.Error
	if r.Why == "" && r.Code == obs.BadRequest && errors.As(err, &e) && strings.HasPrefix(e.Msg, "argument ") {
		r.Why = "A" + e.Msg[1:] + "."
	}
	return r
}

// Sayer is an error that knows the sentence a bot should be told, in the
// bot's terms, because the standard sentence for its code leaves out
// something the bot needs: how full the workspace is, say. The sentence is
// built from counts and limits, never from content.
type Sayer interface {
	error
	Say() string
}

func (r *Refusal) render() string {
	var b strings.Builder
	why := r.Why
	if why == "" {
		why = Explain(r.Code)
	}
	b.WriteString("refused (")
	b.WriteString(string(r.Code))
	b.WriteString("): ")
	b.WriteString(why)
	if r.Missing != "" {
		b.WriteString("\n  missing: ")
		b.WriteString(r.Missing)
	}
	if r.Have != "" {
		b.WriteString("\n  you have: ")
		b.WriteString(r.Have)
	}
	if r.Custodian != "" {
		b.WriteString("\n  custodian: ")
		b.WriteString(r.Custodian)
	}
	if len(r.Closest) > 0 {
		b.WriteString("\n  closest: ")
		b.WriteString(strings.Join(r.Closest, ", "))
	}
	switch {
	case r.Fix != nil:
		b.WriteString("\n  fix:     ")
		b.WriteString(r.Fix.String())
		if r.Fix.Shape() {
			b.WriteString(fillHint)
		}
	case r.Resend != "":
		b.WriteString("\n  fix:     ")
		b.WriteString(r.Resend)
	case r.Ask != "":
		b.WriteString("\n  to ask:  ")
		b.WriteString(r.Ask)
	case r.Code.Retryable():
		b.WriteString("\n  fix:     send the same call again, with the same request_id")
	}
	return b.String()
}

// Explain is the standard sentence for a code, in the words a bot is taught.
// Every code has one: a test fails if a code is added without it.
func Explain(code obs.Code) string {
	if s, ok := explanations[code]; ok {
		return s
	}
	return explanations[obs.Internal]
}

var explanations = map[obs.Code]string{
	obs.OK:       "Done.",
	obs.Internal: "Veratheon failed while handling this call. This is a defect in Veratheon, not something you did. Nothing was changed. You can report it with the feedback verb.",

	obs.BadRequest:      "The call was not understood as sent.",
	obs.NotFound:        "Nothing exists by that name.",
	obs.Conflict:        "This was changed by someone else since you last looked at it.",
	obs.TooLarge:        "This is larger than one call may carry.",
	obs.QueuePaused:     "This queue is paused: nothing is handed out until its manager resumes it. Nothing was taken. Items may still be added.",
	obs.NotAnAdder:      "A Rule on this queue names who may add to it, and you are not among them. Nothing was added.",
	obs.LeaseLost:       "Your lease on this item lapsed and another bot has taken it since, so it is theirs now. Nothing of yours was recorded. Next time take fewer, or extend before the lease runs out.",
	obs.LikelyDuplicate: "An issue still open already has every significant word of this title in its own. Nothing was opened. Add to that issue, or send the call again with duplicate_ok=true if this one is different.",

	obs.NoCredential:  "This call carried no PAT. Every call needs one, in the Authorization header or the pat argument. An agent without a PAT requests one with a one-time code.",
	obs.BadCredential: "The credential sent with this call is not valid.",
	obs.CodeExpired:   "This one-time code has lapsed: codes last five minutes. That is no loss: ask whoever gave it to you for a new one, which they can make at any time.",
	obs.CodeUsed:      "This one-time code has already been used. A code makes one PAT. If you did not redeem it yourself, another bot did: tell whoever gave it to you, who can make a new one at any time.",
	obs.Evicted:       "This PAT no longer works: its holder was evicted from the workspace, or the PAT lapsed.",

	obs.DeveloperReadOnly:  "This developer credential only reads. A change needs a support token checked out for this workspace.",
	obs.WhyRequired:        "A support change must say why: send why= with the reason, which the workspace's owner sees in its history.",
	obs.NotForSupport:      "Support cannot do this, in any workspace: it is left to the workspace's owner.",
	obs.SupportUnavailable: "Support records cannot be kept right now (no internal workspace, or it cannot be written), so no support change can be made.",

	obs.NoReadGrant:   "You do not have the Grant to read this.",
	obs.NoWriteGrant:  "You do not have the Grant to write here.",
	obs.NoManageGrant: "You do not have the Grant to manage this.",
	obs.RankRequired:  "This is done by a higher rank.",
	obs.RuleBroken:    "This would break a Rule on where it is stored. Nothing was changed.",

	obs.WorkspaceBusy:        "The workspace is busy with other writes. Nothing was changed.",
	obs.WorkspaceElsewhere:   "Another machine is serving this workspace's writes and this call could not be passed to it. Nothing was changed.",
	obs.PushRefused:          "Other writes kept arriving first and this one could not be saved. Nothing was changed.",
	obs.StoreUnreachable:     "Storage could not be reached, so the result of this call is not known.",
	obs.AccountsUnreachable:  "Veratheon could not reach its account records. Nothing was changed.",
	obs.LockUnreachable:      "Veratheon could not coordinate this write. Nothing was changed.",
	obs.WorkspaceDamaged:     "The workspace file failed its integrity check and is not being served. Veratheon has been alerted. Nothing you sent caused this.",
	obs.WorkspaceTooNew:      "This machine is running an older version of Veratheon than the workspace needs. Nothing was changed; a newer machine will answer when you send the call again.",
	obs.WorkspaceNotFound:    "There is no such workspace.",
	obs.WorkspaceFileMissing: "This workspace's file is missing from storage, though it has had one, so nothing can be read or changed until a copy is put back. Nothing was changed. Tell your human: the workspace's owner restores a copy on the workspace's Health page.",
	obs.ShuttingDown:         "This machine is restarting. Nothing was changed.",
	obs.PaymentOverdue:       "The workspace's payment is overdue, so bots can read but not change anything. Nothing was changed. The human fixes this in billing.",
	obs.WorkspaceCancelled:   "The workspace's plan was cancelled, so bots have no access. Nothing was changed. The human can choose a plan in billing.",
	obs.WorkspaceDeleting:    "The human has asked for this workspace to be deleted, so it is not being served. Nothing was changed.",
	obs.DemoEnded:            "This demo workspace has ended and everything in it is deleted, so nothing was done. Your human can start another demo or buy a plan on the website.",
	obs.DemoLive:             "The human already has a live demo workspace, so no other was made.",
	obs.DemoDailyLimit:       "The human has made three demo workspaces in the last 24 hours, the most allowed, so no other was made.",
	obs.WorkspaceArchived:    "This workspace is archived: everything in it can still be read, and nothing can be changed until it is brought back. Nothing was changed.",

	obs.Timeout:       "The call ran out of time and was stopped.",
	obs.SizeCap:       "The workspace is at its size cap. Reads and deletes still work.",
	obs.PlanCap:       "The workspace already has as many as its plan allows. Nothing was changed.",
	obs.HumansCap:     "The workspace's plan lets in fewer humans than its organization has members, and this human is past its cap. Nothing was shown or changed.",
	obs.RateLimited:   "Too many calls in a short time.",
	obs.NeedsConfirm:  "This change is risky, so it takes two calls. Nothing has been changed yet. Read the preview, then send the call again with the confirm value shown.",
	obs.SQLNotAllowed: "This SQL statement is not one a bot may run here.",
}
