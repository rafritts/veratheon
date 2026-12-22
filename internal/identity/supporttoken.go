package identity

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// A support token is  vth_support_<checkout>_<workspace>_<lapses>_<mac>
//
//	checkout   the checkout's id, 16 lower-case hex digits
//	workspace  the one workspace it may change, 32 lower-case hex digits
//	lapses     when it stops working, Unix seconds
//	mac        HMAC-SHA256 over everything before it, keyed from the
//	           support secret for this purpose alone, base32 (52 characters)
//
// Unlike a PAT the mac is what authenticates the holder: the token is
// checked by arithmetic alone, with no lookup, so it can be used against
// any workspace file without that file knowing it. Ending one early is
// recorded in the internal workspace, which a change consults.
const supportTokenPrefix = "vth_support_"

// Clock is the time a check is made at.
type Clock func() time.Time

// SupportToken is a support token that passed its mac and has not lapsed.
type SupportToken struct {
	CheckoutID  string
	WorkspaceID string // canonical UUID form
	LapsesAt    time.Time
}

// NewCheckoutID makes a checkout's id.
func NewCheckoutID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", obs.E(obs.Internal, "read random bytes", err)
	}
	return hex.EncodeToString(b), nil
}

// IssueToken makes the token for a checkout. It is shown once and never
// stored.
func (h Hatch) IssueToken(checkoutID, workspaceID string, lapses time.Time) (string, error) {
	if h.tokenKey == nil {
		return "", obs.E(obs.Internal, "support token without a support secret", nil)
	}
	ws, ok := compactUUID(workspaceID)
	if !ok || len(checkoutID) != 16 {
		return "", obs.E(obs.Internal, "support token for a malformed checkout", nil)
	}
	body := supportTokenPrefix + checkoutID + "_" + ws + "_" + strconv.FormatInt(lapses.Unix(), 10)
	return body + "_" + h.tokenMAC(body), nil
}

// ParseToken checks a token's shape, mac and lapse time. Every failure is
// the same obs.BadCredential.
func (h Hatch) ParseToken(token string, now time.Time) (SupportToken, error) {
	bad := obs.E(obs.BadCredential, "support token failed its check", nil)
	if h.tokenKey == nil {
		return SupportToken{}, bad
	}
	rest, ok := strings.CutPrefix(strings.TrimSpace(token), supportTokenPrefix)
	if !ok {
		return SupportToken{}, bad
	}
	parts := strings.Split(rest, "_")
	if len(parts) != 4 || len(parts[0]) != 16 {
		return SupportToken{}, bad
	}
	if _, err := hex.DecodeString(parts[0]); err != nil {
		return SupportToken{}, bad
	}
	ws, ok := expandUUID(parts[1])
	if !ok {
		return SupportToken{}, bad
	}
	secs, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return SupportToken{}, bad
	}
	body := supportTokenPrefix + parts[0] + "_" + parts[1] + "_" + parts[2]
	if !hmac.Equal([]byte(parts[3]), []byte(h.tokenMAC(body))) {
		return SupportToken{}, bad
	}
	lapses := time.Unix(secs, 0).UTC()
	if !now.Before(lapses) {
		return SupportToken{}, bad
	}
	return SupportToken{CheckoutID: parts[0], WorkspaceID: ws, LapsesAt: lapses}, nil
}

func (h Hatch) tokenMAC(body string) string {
	m := hmac.New(sha256.New, h.tokenKey)
	m.Write([]byte(body))
	return strings.ToLower(b32.EncodeToString(m.Sum(nil)))
}

// LooksLikeSupportToken is for scrubbing: a token must never reach a log.
func LooksLikeSupportToken(s string) bool { return strings.Contains(s, supportTokenPrefix) }
