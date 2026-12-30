package app

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/mux/peers"
	"github.com/rafritts/veratheon/internal/updater"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	s, err := New(Config{
		ConfigDir: t.TempDir(),
		Port:      8372,
		HasFixed:  true,
		Build:     BuildInfo{ID: "test-build-1"},
		Logf:      func(string, ...any) {},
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
	pageHTML := rec.Body.String()
	for _, want := range []string{`id="icon-sprite"`, `name="veratheon-build" content="test-build-1"`, `name="veratheon-fonts"`, `name="veratheon-peer-origins"`} {
		if !strings.Contains(pageHTML, want) {
			t.Errorf("GET / missing %q", want)
		}
	}
	// Verify bundled fonts meta payload is valid and populated with expected schema.
	reFonts := regexp.MustCompile(`<meta name="veratheon-fonts" content="([^"]+)">`)
	fm := reFonts.FindStringSubmatch(pageHTML)
	if len(fm) != 2 {
		t.Fatalf("missing veratheon-fonts content attribute")
	}
	var fontsMeta struct {
		Default string             `json:"default"`
		Packs   []hostcfg.FontPack `json:"packs"`
	}
	if err := json.Unmarshal([]byte(html.UnescapeString(fm[1])), &fontsMeta); err != nil {
		t.Fatalf("unmarshal veratheon-fonts: %v", err)
	}
	if fontsMeta.Default != hostcfg.DefaultFontID || len(fontsMeta.Packs) < 4 {
		t.Fatalf("unexpected fonts payload: default=%q packs=%d", fontsMeta.Default, len(fontsMeta.Packs))
	}
	var foundJB bool
	for _, p := range fontsMeta.Packs {
		if p.ID == "jetbrains-mono" {
			foundJB = true
			if p.Name != "JetBrains Mono" || p.Weight != 400 || p.BoldWeight != 700 || len(p.Faces) == 0 {
				t.Fatalf("malformed jetbrains-mono pack: %+v", p)
			}
		}
	}
	if !foundJB {
		t.Fatalf("jetbrains-mono pack missing from veratheon-fonts")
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

	for _, asset := range []string{"/vendor/xterm/lib/xterm.mjs", "/vendor/hljs/core.js", "/icons/agents/claude.svg"} {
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

	// Overview payload shape: structured log entries and MCP info.
	s.logf("test server started on 8372")
	ovRec := doReq(s, http.MethodGet, "/api/host/overview", "127.0.0.1:8372", "", nil)
	var ov map[string]any
	if err := json.Unmarshal(ovRec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	logs, _ := ov["log"].([]any)
	if len(logs) == 0 {
		t.Fatalf("expected structured log entry, got %v", ov["log"])
	}
	firstLog, _ := logs[0].(map[string]any)
	if firstLog["text"] != "test server started on 8372" || firstLog["level"] != "info" || firstLog["at"] == nil {
		t.Fatalf("unexpected log entry: %#v", firstLog)
	}
	srvMap, _ := ov["server"].(map[string]any)
	mcpMap, _ := srvMap["mcp"].(map[string]any)
	if mcpMap == nil || mcpMap["endpoint"] == "" {
		t.Fatalf("expected server.mcp.endpoint, got %#v", srvMap["mcp"])
	}
}

func TestCloudBrowserTokenAccess(t *testing.T) {
	s := newTestServer(t)

	// Unlinked host refuses https://veratheon.com origin.
	if rec := doReq(s, http.MethodGet, "/api/build", "127.0.0.1:8372", "https://veratheon.com", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("unlinked host expected 403 for cloud origin, got %d", rec.Code)
	}

	tok := GenerateBrowserToken()
	if err := hostcfg.WriteJSON(s.ConfigDir(), "cloud.json", CloudConfig{
		URL:          "https://veratheon.com",
		Token:        "vth_host_test",
		BrowserToken: tok,
		HostID:       s.Host().ID(),
	}); err != nil {
		t.Fatalf("write cloud.json: %v", err)
	}
	s.invalidateCloudCache()

	// CORS preflight from linked cloud origin succeeds with PNA header.
	pre := httptest.NewRequest(http.MethodOptions, "/api/build", nil)
	pre.Host = "127.0.0.1:8372"
	pre.Header.Set("Origin", "https://veratheon.com")
	pre.Header.Set("Access-Control-Request-Private-Network", "true")
	preRec := httptest.NewRecorder()
	s.ServeHTTP(preRec, pre)
	if preRec.Code != http.StatusNoContent {
		t.Fatalf("preflight status=%d, want 204", preRec.Code)
	}
	if preRec.Header().Get("Access-Control-Allow-Origin") != "https://veratheon.com" {
		t.Fatalf("missing ACAO on preflight: %q", preRec.Header().Get("Access-Control-Allow-Origin"))
	}
	if !strings.Contains(preRec.Header().Get("Access-Control-Allow-Headers"), "X-Veratheon-Token") {
		t.Fatalf("missing X-Veratheon-Token in ACAH: %q", preRec.Header().Get("Access-Control-Allow-Headers"))
	}
	if preRec.Header().Get("Access-Control-Allow-Private-Network") != "true" {
		t.Fatalf("missing PNA header on preflight")
	}

	// Missing or wrong token from linked cloud origin is refused.
	if rec := doReq(s, http.MethodGet, "/api/build", "127.0.0.1:8372", "https://veratheon.com", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("missing token expected 403, got %d", rec.Code)
	}
	bad := httptest.NewRequest(http.MethodGet, "/api/build", nil)
	bad.Host = "127.0.0.1:8372"
	bad.Header.Set("Origin", "https://veratheon.com")
	bad.Header.Set("X-Veratheon-Token", "wrong-token")
	badRec := httptest.NewRecorder()
	s.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("wrong token expected 403, got %d", badRec.Code)
	}

	// Foreign origin is refused even with valid token.
	evil := httptest.NewRequest(http.MethodGet, "/api/build", nil)
	evil.Host = "127.0.0.1:8372"
	evil.Header.Set("Origin", "https://evil.example")
	evil.Header.Set("X-Veratheon-Token", tok)
	evilRec := httptest.NewRecorder()
	s.ServeHTTP(evilRec, evil)
	if evilRec.Code != http.StatusForbidden {
		t.Fatalf("foreign origin with valid token expected 403, got %d", evilRec.Code)
	}

	// Valid header token from linked cloud origin succeeds (including cross-site Sec-Fetch-Site).
	okReq := httptest.NewRequest(http.MethodPut, "/api/host", strings.NewReader(`{"name":"cloud-box"}`))
	okReq.Host = "127.0.0.1:8372"
	okReq.Header.Set("Origin", "https://veratheon.com")
	okReq.Header.Set("Sec-Fetch-Site", "cross-site")
	okReq.Header.Set("Content-Type", "application/json")
	okReq.Header.Set("X-Veratheon-Token", tok)
	okRec := httptest.NewRecorder()
	s.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("valid cloud PUT /api/host status=%d body=%s", okRec.Code, okRec.Body.String())
	}
	if okRec.Header().Get("Access-Control-Allow-Origin") != "https://veratheon.com" {
		t.Fatalf("missing ACAO on cloud response")
	}

	// Query token is refused on REST endpoints (restricted to WebSocket upgrades).
	qReq := httptest.NewRequest(http.MethodGet, "/api/build?token="+tok, nil)
	qReq.Host = "127.0.0.1:8372"
	qReq.Header.Set("Origin", "https://veratheon.com")
	qReq.Header.Set("Sec-Fetch-Site", "cross-site")
	qRec := httptest.NewRecorder()
	s.ServeHTTP(qRec, qReq)
	if qRec.Code != http.StatusForbidden {
		t.Fatalf("query token on REST endpoint expected 403, got %d", qRec.Code)
	}
}

func TestTailscaleCallerIdentityAndSameSiteGuards(t *testing.T) {
	s := newTestServer(t)
	s.observeTailscale(&peers.TailscaleStatusData{
		BackendState: "Running",
		Self: &peers.TailscaleNode{
			ID:           "self-1",
			HostName:     "macmini",
			DNSName:      "macmini.tail123.ts.net.",
			UserID:       42,
			TailscaleIPs: []string{"100.64.0.1"},
		},
		User: map[string]peers.TailscaleUserProfile{
			"42": {LoginName: "owner@example.com"},
		},
		Peer: map[string]peers.TailscaleNode{
			"owned-phone": {
				ID:           "peer-owned",
				DNSName:      "iphone.tail123.ts.net.",
				UserID:       42,
				TailscaleIPs: []string{"100.64.0.2"},
			},
			"other-user": {
				ID:           "peer-other",
				DNSName:      "coworker.tail123.ts.net.",
				UserID:       99,
				TailscaleIPs: []string{"100.64.0.9"},
			},
			"tagged-ci": {
				ID:           "peer-tagged",
				DNSName:      "ci.tail123.ts.net.",
				UserID:       42,
				Tags:         []string{"tag:ci"},
				TailscaleIPs: []string{"100.64.0.10"},
			},
		},
	})

	// Owned untagged device passes Tailscale identity verification.
	okReq := httptest.NewRequest(http.MethodGet, "/api/build", nil)
	okReq.Host = "127.0.0.1:8372"
	okReq.Header.Set("X-Forwarded-For", "100.64.0.2")
	okReq.Header.Set("Tailscale-User-Login", "owner@example.com")
	okRec := httptest.NewRecorder()
	s.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("owned tailscale caller expected 200, got %d body=%s", okRec.Code, okRec.Body.String())
	}

	// Another user on the same tailnet is refused.
	otherReq := httptest.NewRequest(http.MethodGet, "/api/build", nil)
	otherReq.Host = "127.0.0.1:8372"
	otherReq.Header.Set("X-Forwarded-For", "100.64.0.9")
	otherReq.Header.Set("Tailscale-User-Login", "coworker@example.com")
	otherRec := httptest.NewRecorder()
	s.ServeHTTP(otherRec, otherReq)
	if otherRec.Code != http.StatusForbidden {
		t.Fatalf("other tailscale user expected 403, got %d", otherRec.Code)
	}

	// Tagged node (missing login or tagged IP) is refused.
	tagReq := httptest.NewRequest(http.MethodGet, "/api/build", nil)
	tagReq.Host = "127.0.0.1:8372"
	tagReq.Header.Set("X-Forwarded-For", "100.64.0.10")
	tagRec := httptest.NewRecorder()
	s.ServeHTTP(tagRec, tagReq)
	if tagRec.Code != http.StatusForbidden {
		t.Fatalf("tagged tailscale node expected 403, got %d", tagRec.Code)
	}

	// /mcp refuses Tailscale-proxied requests even from an owned device.
	mcpProxied := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	mcpProxied.Host = "127.0.0.1:8372"
	mcpProxied.Header.Set("X-Forwarded-For", "100.64.0.2")
	mcpProxied.Header.Set("Tailscale-User-Login", "owner@example.com")
	mcpRec := httptest.NewRecorder()
	s.ServeHTTP(mcpRec, mcpProxied)
	if mcpRec.Code != http.StatusForbidden {
		t.Fatalf("proxied /mcp expected 403, got %d", mcpRec.Code)
	}

	// Sec-Fetch-Site: same-site without Origin is refused on /api/*.
	sameSiteReq := httptest.NewRequest(http.MethodGet, "/api/build", nil)
	sameSiteReq.Host = "127.0.0.1:8372"
	sameSiteReq.Header.Set("Sec-Fetch-Site", "same-site")
	sameSiteRec := httptest.NewRecorder()
	s.ServeHTTP(sameSiteRec, sameSiteReq)
	if sameSiteRec.Code != http.StatusForbidden {
		t.Fatalf("same-site GET /api/build expected 403, got %d", sameSiteRec.Code)
	}
}

func TestRemoteCloudLinkFlow(t *testing.T) {
	var heartbeats atomic.Int32
	var cloudURL string
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/device/start":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":               "vth_dev_test",
				"user_code":                 "ABCD-EFGH",
				"verification_uri":          cloudURL + "/link",
				"verification_uri_complete": cloudURL + "/link?code=ABCD-EFGH",
				"interval":                  1,
				"expires_in":                30,
			})
		case "/api/device/poll":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "approved",
				"token":  "vth_host_testtoken",
				"email":  "owner@example.com",
			})
		case "/api/hosts/heartbeat":
			heartbeats.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer cloudSrv.Close()
	cloudURL = cloudSrv.URL
	t.Setenv("VERATHEON_CLOUD_URL", cloudURL)

	s := newTestServer(t)

	// Before linking, /api/build reports cloudLinked=false.
	b1 := doReq(s, http.MethodGet, "/api/build", "127.0.0.1:8372", "", nil)
	if b1.Code != http.StatusOK || !strings.Contains(b1.Body.String(), `"cloudLinked":false`) {
		t.Fatalf("expected cloudLinked:false before link, got %d %s", b1.Code, b1.Body.String())
	}

	// Start remote link flow.
	rec := doReq(s, http.MethodPost, "/api/host/cloud/link", "127.0.0.1:8372", "http://127.0.0.1:8372", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/host/cloud/link expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	var started CloudLinkStart
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatalf("decode start: %v", err)
	}
	if started.UserCode != "ABCD-EFGH" || started.VerificationURIComplete != cloudURL+"/link?code=ABCD-EFGH" {
		t.Fatalf("unexpected start reply: %+v", started)
	}

	// Background poller completes within ~2s, saves cloud.json, flips cloudLinked=true, and heartbeats.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		b2 := doReq(s, http.MethodGet, "/api/build", "127.0.0.1:8372", "", nil)
		if strings.Contains(b2.Body.String(), `"cloudLinked":true`) && heartbeats.Load() > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	b2 := doReq(s, http.MethodGet, "/api/build", "127.0.0.1:8372", "", nil)
	if !strings.Contains(b2.Body.String(), `"cloudLinked":true`) || heartbeats.Load() == 0 {
		t.Fatalf("expected cloudLinked:true and heartbeat after approval, got %s hb=%d", b2.Body.String(), heartbeats.Load())
	}

	// Subsequent link without relink reports alreadyLinked:true.
	rec2 := doReq(s, http.MethodPost, "/api/host/cloud/link", "127.0.0.1:8372", "http://127.0.0.1:8372", map[string]any{})
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), `"alreadyLinked":true`) {
		t.Fatalf("expected alreadyLinked:true on second link, got %d %s", rec2.Code, rec2.Body.String())
	}
}

func TestHostUpdateEndpoint(t *testing.T) {
	s := newTestServer(t)
	restarted := make(chan string, 1)
	s.upd.checkFn = func(_ context.Context, _ updater.CheckOptions) (*updater.CheckResult, error) {
		return &updater.CheckResult{
			Current:         "v0.1.4",
			Latest:          "v0.1.5",
			UpdateAvailable: true,
			ReleaseURL:      "https://github.com/rafritts/veratheon/releases/tag/v0.1.5",
			CanUpdate:       true,
		}, nil
	}
	s.upd.installFn = func(_ context.Context, _ updater.InstallOptions) (*updater.InstallResult, error) {
		return &updater.InstallResult{
			FromVersion:     "v0.1.4",
			ToVersion:       "v0.1.5",
			TargetBin:       "/tmp/fake-veratheon",
			Checksum:        strings.Repeat("a", 64),
			Installed:       true,
			VerifiedVersion: "veratheon v0.1.5",
		}, nil
	}
	s.upd.onRestart = func(bin string) { restarted <- bin }

	rec := doReq(s, http.MethodGet, "/api/host/update", "127.0.0.1:8372", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"updateAvailable":true`) {
		t.Fatalf("GET /api/host/update got %d %s", rec.Code, rec.Body.String())
	}
	post := doReq(s, http.MethodPost, "/api/host/update", "127.0.0.1:8372", "http://127.0.0.1:8372", map[string]any{})
	if post.Code != http.StatusOK || !strings.Contains(post.Body.String(), `"restarting":true`) {
		t.Fatalf("POST /api/host/update got %d %s", post.Code, post.Body.String())
	}
	select {
	case bin := <-restarted:
		if bin != "/tmp/fake-veratheon" {
			t.Fatalf("unexpected restart bin: %q", bin)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected restart hook to be invoked")
	}
}

func TestCloudSyncOnlyOnChange(t *testing.T) {
	var hits atomic.Int32
	var status atomic.Int32
	status.Store(http.StatusOK)

	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/hosts/heartbeat" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		w.WriteHeader(int(status.Load()))
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer cloudSrv.Close()

	s := newTestServer(t)
	if err := hostcfg.WriteJSON(s.ConfigDir(), "cloud.json", CloudConfig{
		URL:          cloudSrv.URL,
		Token:        "vth_host_sync_test",
		BrowserToken: GenerateBrowserToken(),
		HostID:       s.Host().ID(),
	}); err != nil {
		t.Fatalf("write cloud.json: %v", err)
	}

	ctx := context.Background()
	// 1. First sync sends once.
	if synced, retry := s.sendCloudSync(ctx, false); !synced || retry {
		t.Fatalf("first sync got synced=%v retry=%v, want true/false", synced, retry)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 hit after initial sync, got %d", hits.Load())
	}

	// 2. Unchanged metadata sends zero additional requests.
	if synced, retry := s.sendCloudSync(ctx, false); synced || retry {
		t.Fatalf("unchanged sync got synced=%v retry=%v, want false/false", synced, retry)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected still 1 hit when metadata unchanged, got %d", hits.Load())
	}

	// 3. Changing host name/color causes a new sync.
	s.Host().SetName("renamed-box")
	if synced, retry := s.sendCloudSync(ctx, false); !synced || retry {
		t.Fatalf("renamed sync got synced=%v retry=%v, want true/false", synced, retry)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 hits after rename, got %d", hits.Load())
	}

	// 4. 503 signals retry and does not advance digest so subsequent attempt succeeds.
	status.Store(http.StatusServiceUnavailable)
	s.Host().SetColor("blue")
	if synced, retry := s.sendCloudSync(ctx, false); synced || !retry {
		t.Fatalf("503 sync got synced=%v retry=%v, want false/true", synced, retry)
	}
	status.Store(http.StatusOK)
	if synced, retry := s.sendCloudSync(ctx, false); !synced || retry {
		t.Fatalf("retry after 503 got synced=%v retry=%v, want true/false", synced, retry)
	}
	if hits.Load() != 4 {
		t.Fatalf("expected 4 hits after 503 + retry, got %d", hits.Load())
	}

	// 5. 401 stops retrying for the same token until cloud.json changes.
	status.Store(http.StatusUnauthorized)
	s.Host().SetColor("green")
	if synced, retry := s.sendCloudSync(ctx, false); synced || retry {
		t.Fatalf("401 sync got synced=%v retry=%v, want false/false", synced, retry)
	}
	s.Host().SetColor("red")
	if synced, retry := s.sendCloudSync(ctx, false); synced || retry {
		t.Fatalf("post-401 sync with same token should be suppressed, got synced=%v retry=%v", synced, retry)
	}
	if hits.Load() != 5 {
		t.Fatalf("expected 5 hits total (no retry after 401), got %d", hits.Load())
	}
}

func TestWSTicketSingleUseAndOriginBound(t *testing.T) {
	s := newTestServer(t)
	rec := doReq(s, http.MethodPost, "/api/ws-ticket", "127.0.0.1:8372", "http://127.0.0.1:8372", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/ws-ticket status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Ticket    string `json:"ticket"`
		ExpiresIn int    `json:"expiresIn"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Ticket == "" || out.ExpiresIn != 30 {
		t.Fatalf("unexpected ws-ticket response: %s", rec.Body.String())
	}
	// Wrong origin must fail and consume the ticket.
	if _, ok := s.wsTickets.Consume(out.Ticket, "https://evil.example"); ok {
		t.Fatal("ticket accepted for wrong origin")
	}
	// Replaying consumed ticket fails even for the right origin.
	if _, ok := s.wsTickets.Consume(out.Ticket, "http://127.0.0.1:8372"); ok {
		t.Fatal("consumed ticket accepted on replay")
	}
	// Fresh ticket succeeds once for matching origin and then fails on replay.
	rec2 := doReq(s, http.MethodPost, "/api/ws-ticket", "127.0.0.1:8372", "http://127.0.0.1:8372", nil)
	out.Ticket = ""
	_ = json.Unmarshal(rec2.Body.Bytes(), &out)
	if access, ok := s.wsTickets.Consume(out.Ticket, "http://127.0.0.1:8372"); !ok || access != "same" {
		t.Fatalf("fresh ticket consume failed: ok=%v access=%q", ok, access)
	}
	if _, ok := s.wsTickets.Consume(out.Ticket, "http://127.0.0.1:8372"); ok {
		t.Fatal("fresh ticket replayed after consume")
	}
	// Plaintext non-loopback cloud URL must be rejected.
	if _, ok := ValidateCloudURL("http://veratheon.com"); ok {
		t.Fatal("non-loopback http cloud URL should be rejected")
	}
	if _, ok := ValidateCloudURL("https://veratheon.com"); !ok {
		t.Fatal("https cloud URL should be accepted")
	}
}
