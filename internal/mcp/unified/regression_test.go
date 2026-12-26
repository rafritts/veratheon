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
