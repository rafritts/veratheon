package answer

import (
	"errors"
	"strings"

	"github.com/rafritts/veratheon/internal/obs"
)

// Refusal is a call that was not carried out. It always says why in one
// sentence and, wherever one exists, gives the exact call that would work.
type Refusal struct {
	Code obs.Code
	// Why is one plain sentence in the bot's terms. When empty, the
	// standard sentence for the code is used.
	Why string
	// Missing names what stood in the way: the Rule or condition broken.
	Missing string
	// Fix is the call that would have worked. Nil only when nothing the
	// caller can send would help.
	Fix *Call
	// Closest are near-misses for a name that was not found.
	Closest []string
	// Have is what the caller holds when relevant.
	Have string
	// Ask says in plain words how to resolve what is missing, when no call
	// exists.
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
	obs.Internal: "Veratheon failed while handling this call. This is a defect in Veratheon, not something you did. Nothing was changed.",

	obs.BadRequest:      "The call was not understood as sent.",
	obs.NotFound:        "Nothing exists by that name.",
	obs.Conflict:        "This was changed since you last looked at it.",
	obs.TooLarge:        "This is larger than one call may carry.",
	obs.QueuePaused:     "This queue is paused: nothing is handed out until it is resumed. Nothing was taken. Items may still be added.",
	obs.LeaseLost:       "Your lease on this item lapsed and it was taken again since. Nothing of yours was recorded. Next time take fewer, or extend before the lease runs out.",
	obs.LikelyDuplicate: "An issue still open already has every significant word of this title in its own. Nothing was opened. Add to that issue, or send the call again with duplicate_ok=true if this one is different.",

	obs.NoCredential:  "This call carried no credential.",
	obs.BadCredential: "The credential sent with this call is not valid.",
	obs.NoWriteGrant:  "You do not have the Grant to write here.",
	obs.RuleBroken:    "This would break a Rule on where it is stored. Nothing was changed.",

	obs.WorkspaceBusy:        "The workspace is busy with other writes. Nothing was changed.",
	obs.WorkspaceElsewhere:   "Another process is serving this workspace's writes. Nothing was changed.",
	obs.PushRefused:          "Other writes kept arriving first and this one could not be saved. Nothing was changed.",
	obs.StoreUnreachable:     "Storage could not be reached, so the result of this call is not known.",
	obs.AccountsUnreachable:  "Veratheon could not reach its account records. Nothing was changed.",
	obs.LockUnreachable:      "Veratheon could not coordinate this write. Nothing was changed.",
	obs.WorkspaceDamaged:     "The workspace file failed its integrity check and is not being served. Nothing you sent caused this.",
	obs.WorkspaceTooNew:      "This binary is older than the workspace file needs. Nothing was changed.",
	obs.WorkspaceNotFound:    "There is no such workspace.",
	obs.WorkspaceFileMissing: "This workspace's file is missing from storage. Nothing was changed.",
	obs.ShuttingDown:         "Veratheon is restarting. Nothing was changed.",
	obs.WorkspaceDeleting:    "Deletion has been requested for this workspace, so it is not being served. Nothing was changed.",
	obs.WorkspaceArchived:    "This workspace is archived: everything in it can still be read, and nothing can be changed until it is brought back. Nothing was changed.",

	obs.Timeout:              "The call ran out of time and was stopped.",
	obs.SizeCap:              "The workspace is at its size cap. Reads and deletes still work.",
	obs.RateLimited:          "Too many calls in a short time.",
	obs.NeedsConfirm:         "This change is risky, so it takes two calls. Nothing has been changed yet. Read the preview, then send the call again with the confirm value shown.",
	obs.SQLNotAllowed:        "This SQL statement is not allowed here.",
	obs.TailscaleUnavailable: "Tailscale is not installed, not signed in, or not serving this host.",
}
