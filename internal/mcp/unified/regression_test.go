package unified

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/app"
	"github.com/rafritts/veratheon/internal/mux/hostcfg"
)

func TestFeedbackEnvOverridesCloudAndStdioBatch(t *testing.T) {
	srv, _, tok := setupUnified(t)
	if err := hostcfg.WriteJSON(srv.ConfigDir(), "cloud.json", app.CloudConfig{
		URL:    "https://veratheon.com",
		Token:  "vth_host_dummy",
		HostID: srv.Host().ID(),
	}); err != nil {
		t.Fatal(err)
	}

	// Feedback server with empty FeedbackURL should honor VERATHEON_FEEDBACK_URL=off over cloud.json.
	u := New(Config{App: srv, HostToken: tok, Version: "test"})
	t.Setenv("VERATHEON_FEEDBACK_URL", "off")
	if _, _, enabled := u.feedbackEndpoint(); enabled {
		t.Fatal("expected VERATHEON_FEEDBACK_URL=off to override cloud.json")
	}

	// stdio bridge forwards JSON-RPC batch responses instead of dropping them as notifications.
	in := strings.NewReader(`[{"jsonrpc":"2.0","id":1,"method":"tools/list"}]` + "\n")
	var out bytes.Buffer
	err := RunStdio(context.Background(), StdioOptions{
		Endpoint: "http://127.0.0.1:8372/mcp",
		Token:    tok,
		In:       in,
		Out:      &out,
		Client:   &http.Client{Transport: handlerRT{h: srv}},
	})
	if err != nil {
		t.Fatalf("RunStdio batch: %v", err)
	}
	if !strings.Contains(out.String(), `"terminal"`) {
		t.Fatalf("expected batch response on stdout, got: %q", out.String())
	}
}

func TestFeedbackLiveSecretAndRateLimit(t *testing.T) {
	srv, _, tok := setupUnified(t)
	if err := hostcfg.WriteJSON(srv.ConfigDir(), "cloud.json", app.CloudConfig{
		URL:          "https://veratheon.com",
		Token:        "custom-cloud-token-12345678",
		BrowserToken: "custom-browser-token-98765432",
		HostID:       srv.Host().ID(),
	}); err != nil {
		t.Fatal(err)
	}
	// Live host token must be blocked even if it does not match a prefix regex.
	resp := mcpRPC(t, srv, tok, "", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "feedback", "arguments": map[string]any{
			"op": "create", "title": "Token check", "steps": "leaked " + tok,
		}},
	})
	if txt, isErr := callText(t, resp); !isErr || !strings.Contains(txt, "NEVER send project data") {
		t.Fatalf("expected live hostToken refusal, got isErr=%v txt=%s", isErr, txt)
	}
	// Tailscale auth keys must be blocked.
	respTS := mcpRPC(t, srv, tok, "", map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "feedback", "arguments": map[string]any{
			"op": "create", "title": "Tailscale key check", "steps": "used tskey-auth-k1234567890abcdef12345",
		}},
	})
	if txt, isErr := callText(t, respTS); !isErr || !strings.Contains(txt, "NEVER send project data") {
		t.Fatalf("expected tskey refusal, got isErr=%v txt=%s", isErr, txt)
	}
	// Rate limit kicks in after feedbackRateLimit submissions within a minute.
	for i := 0; i < feedbackRateLimit; i++ {
		r := mcpRPC(t, srv, tok, "", map[string]any{
			"jsonrpc": "2.0", "id": 10 + i, "method": "tools/call",
			"params": map[string]any{"name": "feedback", "arguments": map[string]any{
				"op": "create", "duplicate_ok": true,
				"title": "Distinct bug report number " + string(rune('A'+i)),
				"steps": "Repro step",
			}},
		})
		if txt, isErr := callText(t, r); isErr {
			t.Fatalf("submission %d unexpectedly failed: %s", i, txt)
		}
	}
	over := mcpRPC(t, srv, tok, "", map[string]any{
		"jsonrpc": "2.0", "id": 99, "method": "tools/call",
		"params": map[string]any{"name": "feedback", "arguments": map[string]any{
			"op": "create", "duplicate_ok": true,
			"title": "Over limit report", "steps": "Repro step",
		}},
	})
	if txt, isErr := callText(t, over); !isErr || !strings.Contains(txt, "Too many feedback reports") {
		t.Fatalf("expected rate limit refusal, got isErr=%v txt=%s", isErr, txt)
	}
}
