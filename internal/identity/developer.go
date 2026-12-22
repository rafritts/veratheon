package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// DeveloperHeader carries what a maintainer of Veratheon presents to either
// door: the developer secret (VTH_DEVELOPER_SECRET), the support secret
// (VTH_SUPPORT_SECRET) or a support token checked out with the support
// secret. It is never taken as an argument: arguments sit closer to logs
// and transcripts than headers do.
const DeveloperHeader = "X-Veratheon-Developer"

// Access is what the header opened.
type Access string

const (
	// NoAccess: no header, a wrong value, a lapsed token, or no hatch.
	NoAccess Access = ""
	// ReadAccess is the developer secret: read any workspace, change none.
	ReadAccess Access = "developer"
	// SupportAccess is the support secret, or a support token. The secret
	// reads as ReadAccess does and checks tokens out; only a token, in its
	// own workspace, may change anything.
	SupportAccess Access = "support"
)

// Presented is what a call's header turned out to be.
type Presented struct {
	Access Access
	// Token is set when a support token was presented. It has passed its
	// mac and its lapse time; whether it was checked in early is known
	// only to the internal workspace.
	Token *SupportToken
}

// CapKey is what a cap on Veratheon's own maintainers' calls counts: the
// developer secret, the support secret, or one support token. A secret is
// counted as one caller from every address, so a leaked one is held to the
// cap however widely it is used.
func (p Presented) CapKey() string {
	if p.Token != nil {
		return "token:" + p.Token.CheckoutID
	}
	return string(p.Access)
}

// Hatch checks the developer and support secrets and the support tokens.
// The zero value has neither secret, and then nothing developer-related
// exists: Open is false and every header is NoAccess.
type Hatch struct {
	developer, support []byte
	tokenKey           []byte
}

// NewHatch takes the two secrets, each optional. A secret shorter than 32
// bytes is refused, for the reason a short PAT secret is, and so are two
// equal secrets: the service could not tell which one it was sent.
func NewHatch(developerSecret, supportSecret string) (Hatch, error) {
	var h Hatch
	for _, s := range []struct {
		name, v string
		into    *[]byte
	}{{"developer", developerSecret, &h.developer}, {"support", supportSecret, &h.support}} {
		if s.v == "" {
			continue
		}
		if len(s.v) < 32 {
			return Hatch{}, obs.Ef(obs.Internal, nil, "%s secret must be at least 32 bytes", s.name)
		}
		*s.into = []byte(s.v)
	}
	if h.developer != nil && h.support != nil && subtle.ConstantTimeCompare(h.developer, h.support) == 1 {
		return Hatch{}, obs.E(obs.Internal, "developer and support secrets must differ", nil)
	}
	if h.support != nil {
		m := hmac.New(sha256.New, h.support)
		m.Write([]byte("veratheon derived key\x00support token"))
		h.tokenKey = m.Sum(nil)
	}
	return h, nil
}

// Open reports whether either secret is configured.
func (h Hatch) Open() bool { return h.developer != nil || h.support != nil }

// SupportOpen reports whether the support secret is configured, without
// which nothing can be checked out.
func (h Hatch) SupportOpen() bool { return h.support != nil }

// Asked reports whether the call presents anything in the header, right or
// wrong. Without the hatch the header means nothing and this is false.
func (h Hatch) Asked(hdr http.Header) bool {
	return h.Open() && strings.TrimSpace(hdr.Get(DeveloperHeader)) != ""
}

// Check works out what the header holds, comparing secrets in constant
// time. now decides whether a token has lapsed.
func (h Hatch) Check(hdr http.Header, now Clock) Presented {
	got := strings.TrimSpace(hdr.Get(DeveloperHeader))
	if got == "" || !h.Open() {
		return Presented{}
	}
	if strings.HasPrefix(got, supportTokenPrefix) {
		t, err := h.ParseToken(got, now())
		if err != nil {
			return Presented{}
		}
		return Presented{Access: SupportAccess, Token: &t}
	}
	dev := h.developer != nil && subtle.ConstantTimeCompare([]byte(got), h.developer) == 1
	sup := h.support != nil && subtle.ConstantTimeCompare([]byte(got), h.support) == 1
	switch {
	case dev:
		return Presented{Access: ReadAccess}
	case sup:
		return Presented{Access: SupportAccess}
	}
	return Presented{}
}
