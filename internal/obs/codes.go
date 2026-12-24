package obs

// Code is a stable, content-free name for an outcome. Codes appear in logs,
// in operational events and in answers to callers, so a code never carries
// user content.
//
// Every code used anywhere in the service is declared in this file.
type Code string

const (
	// OK is the code of a call that did what was asked.
	OK Code = "ok"

	// Internal is a defect in Veratheon.
	Internal Code = "internal"

	// Caller mistakes.
	BadRequest      Code = "bad_request"
	NotFound        Code = "not_found"
	Conflict        Code = "conflict"
	TooLarge        Code = "too_large"
	LikelyDuplicate Code = "likely_duplicate"
	QueuePaused     Code = "queue_paused"
	LeaseLost       Code = "lease_lost"

	// Auth & safety.
	NoCredential  Code = "no_credential"
	BadCredential Code = "bad_credential"
	NoWriteGrant  Code = "no_write_grant" // multiplexer terminal/* safety switch
	RuleBroken    Code = "rule_broken"

	// Storage. Retry is the right response to all of these.
	WorkspaceBusy        Code = "workspace_busy"
	PushRefused          Code = "push_refused"
	StoreUnreachable     Code = "store_unreachable"
	LockUnreachable      Code = "lock_unreachable"
	AccountsUnreachable  Code = "accounts_unreachable"
	WorkspaceDamaged     Code = "workspace_damaged"
	WorkspaceTooNew      Code = "workspace_too_new"
	WorkspaceElsewhere   Code = "workspace_elsewhere"
	WorkspaceNotFound    Code = "workspace_not_found"
	WorkspaceFileMissing Code = "workspace_file_missing"
	ShuttingDown         Code = "shutting_down"

	// Workspace lifecycle states.
	WorkspaceDeleting Code = "workspace_deleting"
	WorkspaceArchived Code = "workspace_archived"

	// Limits & SQL safety.
	Timeout              Code = "timeout"
	SizeCap              Code = "size_cap"
	RateLimited          Code = "rate_limited"
	NeedsConfirm         Code = "needs_confirm"
	SQLNotAllowed        Code = "sql_not_allowed"
	TailscaleUnavailable Code = "tailscale_unavailable"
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
