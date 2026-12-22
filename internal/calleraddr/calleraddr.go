// Package calleraddr finds the address a call is counted by in the
// per-address caps (one-time code redemptions, failed credentials,
// visitors' reads), and turns it into the key those caps count.
//
// Three sources, in this order of trust:
//
//   - The visitor's address the website names in VisitorHeader, believed
//     only beside the website's shared secret (VTH_WEB_SECRET) in
//     WebSecretHeader. The website calls from Vercel's servers, so without
//     it every visitor and every signed-in human would be counted as one of
//     Vercel's few addresses.
//   - The trusted proxy's header (VTH_ADDR_HEADER, Fly-Client-IP on Fly).
//     Fly's proxy sets it on every request and a caller cannot replace it:
//     checked 2026-12-14 against the hosted service, where 70 calls with a
//     bad token, each sending a different Fly-Client-IP, were all counted
//     as one address and refused after the 30th.
//   - The connection's own address, where there is no proxy.
//
// A caller's own X-Forwarded-For is never read.
package calleraddr

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// The headers the website sends to name the visitor it calls for.
const (
	WebSecretHeader = "X-Veratheon-Web-Secret"
	VisitorHeader   = "X-Veratheon-Visitor-Addr"
)

// Source says which headers a door believes.
type Source struct {
	// ProxyHeader is the trusted proxy's client address header; empty
	// where there is no proxy.
	ProxyHeader string
	// WebSecret is VTH_WEB_SECRET; empty: no call can name a visitor. Only
	// the human API is called by the website, so only it sets this.
	WebSecret string
}

// Key is the address r is counted by, as Key gives it.
func (s Source) Key(r *http.Request) string { return Key(s.Addr(r)) }

// Addr is the caller's address as found, before Key.
func (s Source) Addr(r *http.Request) string {
	if s.Website(r) {
		if v := strings.TrimSpace(r.Header.Get(VisitorHeader)); v != "" {
			return v
		}
	}
	if s.ProxyHeader != "" {
		if v := strings.TrimSpace(r.Header.Get(s.ProxyHeader)); v != "" {
			return v
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// Website reports whether r carries the website's shared secret.
func (s Source) Website(r *http.Request) bool {
	if s.WebSecret == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(r.Header.Get(WebSecretHeader)), []byte(s.WebSecret)) == 1
}

// Key is what a per-address cap counts: an IPv4 address as itself, and an
// IPv6 address by its /64, the block one subscriber is normally given, so
// a caller cannot get a fresh count by moving within its own block
// (SECURITY_REVIEW_2026-12-10.md, finding 8). An IPv4 address written as
// IPv6 (::ffff:a.b.c.d) is the IPv4 address. Anything that is not an
// address is counted as the text it is.
func Key(addr string) string {
	addr = strings.TrimSpace(addr)
	ip, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(addr, "["), "]"))
	if err != nil {
		return addr
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is4() {
		return ip.String()
	}
	return netip.PrefixFrom(ip, 64).Masked().String()
}
