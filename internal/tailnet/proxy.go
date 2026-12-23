package tailnet

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strings"
)

// newProxy passes admitted requests to the Veratheon server on loopback, WebSockets included.
//
// The Host header is preserved as sent by the browser so Veratheon's Host/Origin checks keep
// their meaning. Incoming identity headers (Tailscale-*, Forwarded, X-Forwarded-*, Authorization)
// are stripped and X-Forwarded-For is set to the admitted tailnet caller address.
// FlushInterval -1 streams chunks immediately for low-latency terminal I/O.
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
			logs.note(fmt.Sprintf("the Veratheon server did not answer on loopback port %d", port))
			rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
			rw.WriteHeader(http.StatusBadGateway)
			rw.Write([]byte("Veratheon is not answering on this machine\n"))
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
