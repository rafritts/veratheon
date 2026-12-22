package tailnet

import (
	"context"
	"net/http"
	"time"

	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tailcfg"
)

// whoIser is the one question the caller check asks Tailscale: who is at this address.
// *local.Client answers it; tests substitute their own.
type whoIser interface {
	WhoIs(ctx context.Context, remoteAddr string) (*apitype.WhoIsResponse, error)
}

// admit decides whether the device Tailscale names may use tyrant. Only an untagged device
// of the same user as this node, not shared in from another tailnet and not in the netmap
// because this node was shared out to its owner, is let in. This node's own user must be
// known and the node itself untagged: a tagged node belongs to the tailnet, not to a person,
// so there is no "same user" to compare with. The reason is for the helper's log and names
// no person.
func admit(who *apitype.WhoIsResponse, self tailcfg.UserID, selfTagged bool) (ok bool, reason string) {
	switch {
	case selfTagged:
		return false, "this device is tagged, so it has no owner to match"
	case self == 0:
		return false, "this device's owner is not known yet"
	case who == nil || who.Node == nil:
		return false, "Tailscale does not know the caller"
	}
	n := who.Node
	switch {
	case n.IsTagged():
		return false, "the caller is a tagged device"
	case n.Sharer != 0:
		return false, "the caller is shared in from another tailnet"
	case n.Hostinfo.Valid() && n.Hostinfo.ShareeNode():
		return false, "the caller belongs to someone this device is shared with"
	case n.User != self:
		return false, "the caller belongs to another user"
	case who.UserProfile != nil && who.UserProfile.ID != 0 && who.UserProfile.ID != self:
		return false, "the caller's profile belongs to another user"
	}
	return true, ""
}

// selfState is what the caller check needs to know about this node.
type selfState struct {
	user   tailcfg.UserID
	tagged bool
	// The library's state (Running, Starting, NeedsLogin, ...).
	state string
}

// selfIdentity reads this node's state fresh, so a change of owner or tags applies at once.
type selfIdentity func(ctx context.Context) (selfState, error)

// whoisTimeout bounds each question to Tailscale.
const whoisTimeout = 5 * time.Second

// verdict is the answer of the caller check.
type verdict int

const (
	// allow: Tailscale says the caller is the owner's own device.
	allow verdict = iota
	// refuse: Tailscale gave a definite answer, and it is no.
	refuse
	// unsure: Tailscale could not answer (not answering, reconnecting, the caller not in
	// its map right now). A new caller is refused; an open connection gets a short grace
	// (see gate.recheck), so one hiccup does not drop the owner's sessions.
	unsure
)

// checker asks Tailscale about callers. It is shared by the check at accept, the check on
// every request, and the re-checks of open connections.
type checker struct {
	who  whoIser
	self selfIdentity
}

// selfNow is this node's state, judged: unsure when the library cannot say or is
// reconnecting, refuse when it is definitely not on the tailnet as a signed-in device.
func (k *checker) selfNow(ctx context.Context) (selfState, verdict, string) {
	st, err := k.self(ctx)
	switch {
	case err != nil:
		return st, unsure, "Tailscale is not answering"
	case st.state == "Starting":
		return st, unsure, "this device is reconnecting to the tailnet"
	case st.state != "Running":
		return st, refuse, "this device is not signed in to the tailnet"
	}
	return st, allow, ""
}

// judge decides about the caller at addr, given this node's state from selfNow.
func (k *checker) judge(ctx context.Context, self selfState, selfV verdict, selfWhy, addr string) (verdict, string) {
	if selfV != allow {
		return selfV, selfWhy
	}
	who, err := k.who.WhoIs(ctx, addr)
	if err != nil {
		return unsure, "Tailscale could not say who is calling"
	}
	if ok, reason := admit(who, self.user, self.tagged); !ok {
		return refuse, reason
	}
	return allow, ""
}

// check is selfNow and judge in one, for a single caller. user is the owner admitted.
func (k *checker) check(ctx context.Context, addr string) (v verdict, user tailcfg.UserID, reason string) {
	ctx, cancel := context.WithTimeout(ctx, whoisTimeout)
	defer cancel()
	self, sv, why := k.selfNow(ctx)
	v, reason = k.judge(ctx, self, sv, why, addr)
	return v, self.user, reason
}

// guard lets a request through to next only when the check says allow; unsure is a
// refusal too. The connection was already checked when it was accepted (gate.go); this
// check on every request catches a change in between. The refusal says nothing about why
// and closes the connection; the reason goes to the log, counted (logLimiter), without
// the caller's address.
func (k *checker) guard(logs *logLimiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if v, _, reason := k.check(r.Context(), r.RemoteAddr); v != allow {
			logs.note("refused a request: " + reason)
			forbid(rw)
			return
		}
		next.ServeHTTP(rw, r)
	})
}

func forbid(rw http.ResponseWriter) {
	rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-store")
	rw.Header().Set("Connection", "close")
	rw.WriteHeader(http.StatusForbidden)
	rw.Write([]byte("Forbidden\n"))
}
