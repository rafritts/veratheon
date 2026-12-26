package obs

// Code is a stable, content-free name for an outcome. Codes appear in logs
// and in answers to callers, so a code never carries user content.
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

	// Auth & safety.
	NoCredential  Code = "no_credential"
	BadCredential Code = "bad_credential"
	NoWriteGrant  Code = "no_write_grant" // multiplexer terminal/* safety switch

	// Runtime prerequisites.
	TailscaleUnavailable Code = "tailscale_unavailable"
)
