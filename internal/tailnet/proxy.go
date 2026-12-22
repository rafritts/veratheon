package tailnet

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strings"
)

// newProxy passes admitted requests to the tyrant server on loopback, WebSockets included.
//
// The Host header is the one the browser sent, the device's own name on the tailnet. The
// server checks it against its allowlist and compares the page's Origin with it, exactly as
// for a request through `tailscale serve`, so both checks keep their meaning: nothing is
// rewritten to an address the server always accepts.
//
// Headers a caller could use to claim an identity (Tailscale-* as `tailscale serve` sets
// them, and Forwarded / X-Forwarded-*) are removed, so the server never sees a caller's own
// copy. Then one is set: X-Forwarded-For, to the tailnet address of the caller the check
// just admitted, as `tailscale serve` sets it (device-settings.js keeps a machine's settings
// under it). See callerAddr.
//
// Authorization is removed too. Nothing a browser uses sends it; its one use is the agent
// credential of `tyrant mcp` (agent-auth.js), which is only for processes on this host. The
// server already refuses /api/agent/ from here (the X-Forwarded-For set above, and a Host
// that is not its loopback address); without the header, a credential that leaked to a
// device on the tailnet still could not be used through the helper, however the path is
// spelled.
//
// FlushInterval -1 writes every chunk through at once, and an upgraded connection is
// copied both ways as it arrives: typing and terminal output are never held back.
func newProxy(port int, logs *logLimiter) http.Handler {
	target := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", port)}
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			stripIdentity(pr.Out.Header)
			if a, ok := callerAddr(pr.In.RemoteAddr); ok {
				pr.Out.Header.Set("X-Forwarded-For", a)
			}
		},
		FlushInterval: -1,
		ErrorHandler: func(rw http.ResponseWriter, r *http.Request, err error) {
			logs.note(fmt.Sprintf("the Tyrant server did not answer on loopback port %d", port))
			rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
			rw.WriteHeader(http.StatusBadGateway)
			rw.Write([]byte("Tyrant is not answering on this machine\n"))
		},
	}
}

// stripIdentity removes every header that could carry a caller's identity or origin, and
// Authorization (see newProxy).
// (httputil.ReverseProxy's Rewrite mode already drops Forwarded and X-Forwarded-*; this
// does it again so the rule does not depend on that.)
func stripIdentity(h http.Header) {
	for k := range h {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "tailscale-") || strings.HasPrefix(lk, "x-forwarded-") || lk == "forwarded" || lk == "x-real-ip" || lk == "authorization" {
			delete(h, k)
		}
	}
}

// callerAddr is the caller's tailnet address for X-Forwarded-For, from remoteAddr: the
// address of the connection, which net/http fills in from the connection itself and never
// from anything the caller sent. It is the address the caller check (guard) has just
// admitted on this same request.
//
// It is written exactly as `tailscale serve` writes it (ipnlocal's addProxyForwardedHeaders:
// the source address of the connection, netip's form), so a host sees the same identifier
// for a machine whether it runs this helper or `tailscale serve`. A device that calls by
// IPv4 is known by its 100.x address and one that calls by IPv6 by its fd7a: address, as
// with `tailscale serve`; the helper does not map one to the other, since a host behind
// `tailscale serve` could not do the same. (A browser reaches a host by its MagicDNS name,
// and the usual address ordering prefers IPv4 over Tailscale's unique-local IPv6 range on
// every host alike, so the same machine normally uses the same family everywhere.)
// An IPv4 address carried in IPv6 form is written as plain IPv4. Without a valid address
// no header is set, and the server treats the request as from no known machine.
func callerAddr(remoteAddr string) (string, bool) {
	ap, err := netip.ParseAddrPort(remoteAddr)
	if err != nil || !ap.Addr().IsValid() {
		return "", false
	}
	return ap.Addr().Unmap().WithZone("").String(), true
}
