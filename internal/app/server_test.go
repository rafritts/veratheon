package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	s, err := New(Config{
		ConfigDir:      t.TempDir(),
		Port:           8372,
		HasFixed:       true,
		DisableLocalWS: true,
		DisableTailnet: true,
		Build:          BuildInfo{ID: "test-build-1"},
		Logf:           func(string, ...any) {},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.Peers().Refresh(false)
	t.Cleanup(s.Close)
	return s
}

func doReq(s *Server, method, target, host, origin string, body any) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, target, &buf)
	req.Host = host
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestStaticAndHTMLInjection(t *testing.T) {
	s := newTestServer(t)
	rec := doReq(s, http.MethodGet, "/", "127.0.0.1:8372", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status=%d body=%s", rec.Code, rec.Body.String())
	}
	html := rec.Body.String()
	for _, want := range []string{`id="icon-sprite"`, `name="tyrant-build" content="test-build-1"`, `name="tyrant-fonts"`, `name="tyrant-peer-origins"`} {
		if !strings.Contains(html, want) {
			t.Errorf("GET / missing %q", want)
		}
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	req304 := httptest.NewRequest(http.MethodGet, "/", nil)
	req304.Host = "127.0.0.1:8372"
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	s.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304, got %d", rec304.Code)
	}

	for _, asset := range []string{"/vendor/xterm/lib/xterm.js", "/vendor/hljs/core.js", "/icons/agents/claude.svg"} {
		r := doReq(s, http.MethodGet, asset, "127.0.0.1:8372", "", nil)
		if r.Code != http.StatusOK {
			t.Errorf("GET %s status=%d", asset, r.Code)
		}
	}
}

func TestSecurityGuardsAndHostAPI(t *testing.T) {
	s := newTestServer(t)

	// Host header guard.
	if rec := doReq(s, http.MethodGet, "/api/build", "evil.example:8372", "", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign Host, got %d", rec.Code)
	}
	// Foreign Origin guard.
	if rec := doReq(s, http.MethodGet, "/api/build", "127.0.0.1:8372", "https://evil.example", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign Origin, got %d", rec.Code)
	}
	// Write without Origin refused.
	if rec := doReq(s, http.MethodPut, "/api/host", "127.0.0.1:8372", "", map[string]any{"name": "x"}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for write with no Origin, got %d", rec.Code)
	}

	// Valid GET /api/build.
	rec := doReq(s, http.MethodGet, "/api/build", "127.0.0.1:8372", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/build status=%d", rec.Code)
	}
	var b map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil || b["id"] != "test-build-1" {
		t.Fatalf("unexpected build body: %s", rec.Body.String())
	}

	// Valid PUT /api/host with same-origin.
	rec = doReq(s, http.MethodPut, "/api/host", "127.0.0.1:8372", "http://127.0.0.1:8372", map[string]any{"name": "macmini", "color": "blue"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/host status=%d body=%s", rec.Code, rec.Body.String())
	}
	if s.Host().Name() != "macmini" || s.Host().Color() != "blue" {
		t.Fatalf("host not updated: %s / %s", s.Host().Name(), s.Host().Color())
	}

	// Valid PUT /api/host/agents.
	rec = doReq(s, http.MethodPut, "/api/host/agents", "127.0.0.1:8372", "http://127.0.0.1:8372", map[string]any{"enabled": false, "terminals": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/host/agents status=%d", rec.Code)
	}
	if s.Hub().Enabled() || !s.Hub().Terminals() {
		t.Fatalf("agents switches not updated: enabled=%v terminals=%v", s.Hub().Enabled(), s.Hub().Terminals())
	}

	// Overview, peers, push, device-settings.
	for _, ep := range []string{"/api/host/overview", "/api/host/reach", "/api/peers", "/api/push", "/api/device-settings"} {
		r := doReq(s, http.MethodGet, ep, "127.0.0.1:8372", "", nil)
		if r.Code != http.StatusOK {
			t.Errorf("GET %s status=%d body=%s", ep, r.Code, r.Body.String())
		}
	}
}
