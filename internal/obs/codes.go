package obs

// Code is a stable, content-free name for an outcome. Codes appear in logs,
// in operational events and in answers to bots, so a code is never renamed
// once shipped and never carries customer content.
//
// Every code used anywhere in the service is declared in this file. Add new
// ones here, in the group they belong to.
type Code string

const (
	// OK is the code of a call that did what was asked.
	OK Code = "ok"

	// Internal is a defect in Veratheon. A bot can do nothing about it.
	Internal Code = "internal"

	// Caller mistakes.
	BadRequest Code = "bad_request"
	NotFound   Code = "not_found"
	Conflict   Code = "conflict"
	TooLarge   Code = "too_large"
	// LikelyDuplicate: an issue was not opened because it may repeat an
	// active issue whose title holds most of its title. duplicate_ok=true
	// opens it anyway. An issue citing what it cites only warns.
	LikelyDuplicate Code = "likely_duplicate"
	// QueuePaused: a take from a queue its manager has paused. Nothing was
	// taken; the queue says who paused it and why.
	QueuePaused Code = "queue_paused"
	// LeaseLost: a finish, extend or fail on a queue item another bot has
	// taken since the caller's lease lapsed. The work stands with the
	// other bot; the caller's result was not recorded.
	LeaseLost Code = "lease_lost"

	// Identity.
	NoCredential  Code = "no_credential"
	BadCredential Code = "bad_credential"
	CodeExpired   Code = "code_expired"
	CodeUsed      Code = "code_used"
	Evicted       Code = "evicted"
	// Veratheon's own maintainers (the developer tool). DeveloperReadOnly:
	// a developer credential that only reads (the developer secret, or the
	// bare support secret) asked for a change. WhyRequired: a support
	// change carried no why. NotForSupport: an op support may never make,
	// such as issuing a PAT or restoring a copy. SupportUnavailable: there
	// is no internal workspace to keep support records in, or it could not
	// be written, so no support token is issued and no support change made.
	DeveloperReadOnly  Code = "developer_read_only"
	WhyRequired        Code = "why_required"
	NotForSupport      Code = "not_for_support"
	SupportUnavailable Code = "support_unavailable"

	// Grants and Rules. These two families are the only refusals that are
	// about what the caller may do or what the data must be.
	NoReadGrant   Code = "no_read_grant"
	NoWriteGrant  Code = "no_write_grant"
	NoManageGrant Code = "no_manage_grant"
	RankRequired  Code = "rank_required"
	RuleBroken    Code = "rule_broken"
	// NotAnAdder: an add to a queue whose adders Rule does not name the
	// caller, who neither takes from nor manages the queue. Unlike a
	// rule_broken, it is never made anyway with declare=.
	NotAnAdder Code = "not_an_adder"

	// Storage. Retry is the right response to all of these.
	WorkspaceBusy    Code = "workspace_busy"
	PushRefused      Code = "push_refused"
	StoreUnreachable Code = "store_unreachable"
	LockUnreachable  Code = "lock_unreachable"
	// AccountsUnreachable: Supabase, which holds accounts, could not be
	// reached for something other than the lock.
	AccountsUnreachable Code = "accounts_unreachable"
	WorkspaceDamaged    Code = "workspace_damaged"
	WorkspaceTooNew     Code = "workspace_too_new"
	// WorkspaceElsewhere: another machine holds the workspace's lock, so
	// this one wrote nothing and handed the call to it (on Fly, with the
	// replay header). A caller sees it only when the hand-off itself
	// failed.
	WorkspaceElsewhere Code = "workspace_elsewhere"
	WorkspaceNotFound  Code = "workspace_not_found"
	// WorkspaceFileMissing: the store has no current.sqlite for a workspace
	// known to have had one (it has retained copies, here or with the
	// second provider). Nothing makes it a new file; its owner restores one.
	WorkspaceFileMissing Code = "workspace_file_missing"
	ShuttingDown         Code = "shutting_down"

	// Account states (ARCHITECTURE.md section 9). Set by the human's plan
	// and payment, never by a bot.
	PaymentOverdue     Code = "payment_overdue"     // bots are read-only until payment is fixed
	WorkspaceCancelled Code = "workspace_cancelled" // the plan was cancelled: download only
	WorkspaceDeleting  Code = "workspace_deleting"  // deletion requested: nothing is served
	// WorkspaceArchived: the workspace is archived, by its Chief of Staff
	// or the human, and every change is refused until it is brought back.
	WorkspaceArchived Code = "workspace_archived"
	// Demo workspaces (ARCHITECTURE.md section 9, "Demo workspaces").
	// DemoEnded: the demo's time ran out and its content is deleted; every
	// call is refused. DemoLive: the human already has a live demo, so no
	// other is made. DemoDailyLimit: the human made three demos in the
	// last 24 hours.
	DemoEnded      Code = "demo_ended"
	DemoLive       Code = "demo_live"
	DemoDailyLimit Code = "demo_daily_limit"

	// Limits.
	Timeout Code = "timeout"
	SizeCap Code = "size_cap"
	PlanCap Code = "plan_cap" // a plan's cap on how many bots or guests
	// HumansCap: the workspace's plan lets in fewer humans than its
	// organization has members, and this human is past the cap.
	HumansCap     Code = "humans_cap"
	RateLimited   Code = "rate_limited"
	NeedsConfirm  Code = "needs_confirm"
	SQLNotAllowed Code = "sql_not_allowed"
)

// Failure reports whether the code means Veratheon or what it depends on
// broke, as opposed to the caller being told no. Every failure gets one
// error line.
func (c Code) Failure() bool {
	switch c {
	case Internal, StoreUnreachable, LockUnreachable, AccountsUnreachable, WorkspaceDamaged, WorkspaceFileMissing, PushRefused:
		return true
	}
	return false
}

// Retryable reports whether sending the same call again, unchanged, can
// succeed without anyone doing anything else first.
func (c Code) Retryable() bool {
	switch c {
	case WorkspaceBusy, PushRefused, StoreUnreachable, AccountsUnreachable, ShuttingDown, RateLimited,
		WorkspaceTooNew, WorkspaceElsewhere:
		return true
	}
	return false
}
