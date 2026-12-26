package peers

import (
	"bufio"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mux/hostcfg"
)

var (
	relayPathRe = regexp.MustCompile(`^/peer/([^/?#]+)(/[^#]*)$`)
	asciiPathRe = regexp.MustCompile(`^[\x21-\x7e]+$`)
	dotSegRe    = regexp.MustCompile(`(^|/)\.\.?(/|$)`)
	agentAPIRe  = regexp.MustCompile(`(?i)^/api/agent(/|$)`)
)

// RelayCSP is the strict sandboxed CSP applied to every relayed peer response.
const RelayCSP = "default-src 'none'; style-src 'unsafe-inline'; sandbox"

var (
	relayReqHeaders = []string{"Accept", "Content-Type", "Content-Length", "If-None-Match", "If-Modified-Since", "Range"}
	relayWSHeaders  = []string{"Sec-WebSocket-Key", "Sec-WebSocket-Version", "Sec-WebSocket-Extensions", "Sec-WebSocket-Protocol"}
	relayPassBack   = map[string]bool{
		"content-type":        true,
		"content-length":      true,
		"content-encoding":    true,
		"content-range":       true,
		"content-disposition": true,
		"content-language":    true,
		"accept-ranges":       true,
		"cache-control":       true,
		"etag":                true,
		"last-modified":       true,
		"expires":             true,
		"date":                true,
		"retry-after":         true,
	}
	relayWSPassBack = map[string]bool{
		"upgrade":                  true,
		"connection":               true,
		"sec-websocket-accept":     true,
		"sec-websocket-extensions": true,
		"sec-websocket-protocol":   true,
	}
	relayAnswerTimeout = 15 * time.Second
	relayHTTPClient    = &http.Client{
		Transport: &http.Transport{
			ResponseHeaderTimeout: relayAnswerTimeout,
			DialContext:           (&net.Dialer{Timeout: relayAnswerTimeout}).DialContext,
			MaxIdleConns:          32,
			IdleConnTimeout:       90 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

// RelayTarget identifies a trusted peer that can be relayed to.
type RelayTarget struct {
	ID     string
	Name   string
	Origin string
}

// RelayRoute is a parsed /peer/<id><rest> path.
type RelayRoute struct {
	ID   string
	Rest string
}

// IsPeerRequest reports whether rawURL targets the /peer/ relay prefix.
func IsPeerRequest(rawURL string) bool {
	return strings.HasPrefix(rawURL, "/peer/")
}

// ParseRelayPath validates and parses /peer/<id><rest> for kind "http" or "ws".
func ParseRelayPath(rawURL, kind string) *RelayRoute {
	m := relayPathRe.FindStringSubmatch(rawURL)
	if len(m) != 3 || !hostcfg.ValidHostID(m[1]) {
		return nil
	}
	rest := m[2]
	if !asciiPathRe.MatchString(rest) {
		return nil
	}
	pathOnly := rest
	if i := strings.IndexByte(rest, '?'); i >= 0 {
		pathOnly = rest[:i]
	}
	if strings.Contains(pathOnly, `\`) || strings.Contains(pathOnly, "//") {
		return nil
	}
	decoded, err := url.PathUnescape(pathOnly)
	if err != nil {
		return nil
	}
	if strings.Contains(decoded, `\`) || strings.Contains(decoded, "//") ||
		dotSegRe.MatchString(pathOnly) || dotSegRe.MatchString(decoded) ||
		strings.Contains(strings.ToLower(pathOnly), "%2e") {
		return nil
	}
	if kind == "http" && (!strings.HasPrefix(pathOnly, "/api/") || !strings.HasPrefix(decoded, "/api/")) {
		return nil
	}
	if agentAPIRe.MatchString(pathOnly) || agentAPIRe.MatchString(decoded) {
		return nil
	}
	if kind == "ws" && (pathOnly != "/ws" || decoded != "/ws") {
		return nil
	}
	return &RelayRoute{ID: m[1], Rest: rest}
}

// RelayHTTP forwards a single HTTP API request to peer and copies its response back
// with strict security headers and no untrusted control headers.
func RelayHTTP(w http.ResponseWriter, r *http.Request, peer RelayTarget, rest, origin string) {
	targetURL, err := url.Parse(peer.Origin + rest)
	if err != nil {
		writeRelayJSON(w, http.StatusBadRequest, map[string]string{"error": "Bad request"})
		return
	}
	upReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL.String(), r.Body)
	if err != nil {
		writeRelayJSON(w, http.StatusBadRequest, map[string]string{"error": "Bad request"})
		return
	}
	upReq.Host = targetURL.Host
	if r.ContentLength >= 0 {
		upReq.ContentLength = r.ContentLength
	}
	for _, k := range relayReqHeaders {
		if v := r.Header.Get(k); v != "" {
			upReq.Header.Set(k, v)
		}
	}
	if origin != "" {
		upReq.Header.Set("Origin", origin)
	}
	resp, err := relayHTTPClient.Do(upReq)
	if err != nil {
		writeRelayJSON(w, http.StatusBadGateway, map[string]string{"error": peer.Name + " did not answer"})
		return
	}
	defer resp.Body.Close()

	dst := w.Header()
	taken := map[string]bool{
		"x-content-type-options":  true,
		"referrer-policy":         true,
		"x-frame-options":         true,
		"content-security-policy": true,
	}
	for k := range dst {
		taken[strings.ToLower(k)] = true
	}
	for k, vals := range resp.Header {
		low := strings.ToLower(k)
		if !relayPassBack[low] || taken[low] {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
	dst.Set("X-Content-Type-Options", "nosniff")
	dst.Set("Referrer-Policy", "no-referrer")
	dst.Set("X-Frame-Options", "DENY")
	dst.Set("Content-Security-Policy", RelayCSP)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// RelayUpgrade hijacks a WebSocket upgrade request and tunnels it transparently to peer.
func RelayUpgrade(w http.ResponseWriter, r *http.Request, peer RelayTarget, rest, origin string) {
	u, err := url.Parse(peer.Origin)
	if err != nil {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	hostPort := u.Host
	if u.Port() == "" {
		if u.Scheme == "https" {
			hostPort += ":443"
		} else {
			hostPort += ":80"
		}
	}
	dialer := &net.Dialer{Timeout: relayAnswerTimeout}
	var upConn net.Conn
	if u.Scheme == "https" {
		td := &tls.Dialer{NetDialer: dialer, Config: &tls.Config{ServerName: u.Hostname()}}
		upConn, err = td.DialContext(r.Context(), "tcp", hostPort)
	} else {
		upConn, err = dialer.DialContext(r.Context(), "tcp", hostPort)
	}
	if err != nil {
		http.Error(w, "Bad Gateway", http.StatusBadGateway)
		return
	}

	_ = upConn.SetDeadline(time.Now().Add(relayAnswerTimeout))
	var reqBuf strings.Builder
	reqBuf.WriteString("GET " + rest + " HTTP/1.1\r\n")
	reqBuf.WriteString("Host: " + u.Host + "\r\n")
	reqBuf.WriteString("Connection: Upgrade\r\n")
	reqBuf.WriteString("Upgrade: websocket\r\n")
	for _, k := range relayWSHeaders {
		for _, v := range r.Header.Values(k) {
			if v == "" || strings.ContainsAny(v, "\r\n") {
				continue
			}
			reqBuf.WriteString(k + ": " + v + "\r\n")
		}
	}
	if origin != "" && !strings.ContainsAny(origin, "\r\n") {
		reqBuf.WriteString("Origin: " + origin + "\r\n")
	}
	reqBuf.WriteString("\r\n")
	if _, err := io.WriteString(upConn, reqBuf.String()); err != nil {
		_ = upConn.Close()
		http.Error(w, "Bad Gateway", http.StatusBadGateway)
		return
	}

	upBR := bufio.NewReader(upConn)
	upResp, err := http.ReadResponse(upBR, r)
	if err != nil {
		_ = upConn.Close()
		http.Error(w, "Bad Gateway", http.StatusBadGateway)
		return
	}
	if upResp.StatusCode != http.StatusSwitchingProtocols {
		_ = upResp.Body.Close()
		_ = upConn.Close()
		http.Error(w, upResp.Status, upResp.StatusCode)
		return
	}
	_ = upConn.SetDeadline(time.Time{})

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upConn.Close()
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	clientConn, clientRW, err := hj.Hijack()
	if err != nil {
		_ = upConn.Close()
		return
	}

	var respBuf strings.Builder
	respBuf.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
	for k, vals := range upResp.Header {
		low := strings.ToLower(k)
		if !relayWSPassBack[low] {
			continue
		}
		for _, v := range vals {
			if strings.ContainsAny(k+v, "\r\n") {
				continue
			}
			respBuf.WriteString(k + ": " + v + "\r\n")
		}
	}
	respBuf.WriteString("\r\n")
	_, _ = io.WriteString(clientConn, respBuf.String())

	if n := upBR.Buffered(); n > 0 {
		if b, err := upBR.Peek(n); err == nil {
			_, _ = clientConn.Write(b)
			_, _ = upBR.Discard(n)
		}
	}
	if n := clientRW.Reader.Buffered(); n > 0 {
		if b, err := clientRW.Reader.Peek(n); err == nil {
			_, _ = upConn.Write(b)
			_, _ = clientRW.Reader.Discard(n)
		}
	}

	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(clientConn, upConn)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(upConn, clientConn)
		done <- struct{}{}
	}()
	<-done
	_ = clientConn.Close()
	_ = upConn.Close()
}

func writeRelayJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", RelayCSP)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
