package unified

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/app"
)

type handlerRT struct{ h http.Handler }

func (rt handlerRT) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func setupUnified(t *testing.T) (*app.Server, *Server, string) {
	t.Helper()
	dir := t.TempDir()
	srv, err := app.New(app.Config{
		ConfigDir: dir,
		Port:      8372,
		HasFixed:  true,
		Build:     app.BuildInfo{ID: "test-mcp"},
		Logf:      func(string, ...any) {},
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(srv.Close)
	tok, err := WriteAgentFile(dir, 8372)
	if err != nil {
		t.Fatalf("WriteAgentFile: %v", err)
	}
	u := New(Config{App: srv, HostToken: tok, Version: "test", FeedbackURL: "off"})
	srv.SetMCPHandler(u)
	return srv, u, tok
}

func mcpRPC(t *testing.T, h http.Handler, tok, wsSlug string, payload map[string]any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8372/mcp", bytes.NewReader(b))
	req.Host = "127.0.0.1:8372"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if wsSlug != "" {
		req.Header.Set("X-Veratheon-Workspace", wsSlug)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode rpc: %v (raw=%s)", err, rec.Body.String())
	}
	return out
}

func toolNames(t *testing.T, resp map[string]any) []string {
	t.Helper()
	res, _ := resp["result"].(map[string]any)
	rawTools, _ := res["tools"].([]any)
	var names []string
	for _, item := range rawTools {
		if m, ok := item.(map[string]any); ok {
			if n, ok := m["name"].(string); ok {
				names = append(names, n)
			}
		}
	}
	sort.Strings(names)
	return names
}

func callText(t *testing.T, resp map[string]any) (string, bool) {
	t.Helper()
	res, _ := resp["result"].(map[string]any)
	isErr, _ := res["isError"].(bool)
	content, _ := res["content"].([]any)
	if len(content) == 0 {
		return "", isErr
	}
	first, _ := content[0].(map[string]any)
	txt, _ := first["text"].(string)
	return txt, isErr
}

func TestMultiplexerOnlyModeAndGrants(t *testing.T) {
	srv, _, tok := setupUnified(t)

	// Unauthenticated call gets 401.
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8372/mcp", bytes.NewReader(b))
	req.Host = "127.0.0.1:8372"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// Multiplexer-only mode exposes ONLY the 7 core verbs.
	listResp := mcpRPC(t, srv, tok, "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	got := toolNames(t, listResp)
	want := []string{"ask", "device", "enter", "feedback", "notify", "show", "terminal"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("core tools = %v, want %v", got, want)
	}

	// enter op=briefing returns unified Veratheon status block.
	briefResp := mcpRPC(t, srv, tok, "", map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "enter", "arguments": map[string]any{"op": "briefing"}},
	})
	txt, isErr := callText(t, briefResp)
	if isErr {
		t.Fatalf("enter briefing failed: %s", txt)
	}
	for _, needle := range []string{"── Veratheon", "terminals:", "no write Grant on terminal/*", "workspace: none"} {
		if !strings.Contains(txt, needle) {
			t.Errorf("briefing missing %q:\n%s", needle, txt)
		}
	}

	// terminal op=run refused cleanly with Grant grammar when terminals switch is off.
	runResp := mcpRPC(t, srv, tok, "", map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "terminal", "arguments": map[string]any{"op": "run", "cmd": "echo hi"}},
	})
	txt, isErr = callText(t, runResp)
	if !isErr || !strings.Contains(txt, "No write Grant on terminal/*") {
		t.Fatalf("expected write Grant refusal, got isErr=%v txt=%s", isErr, txt)
	}

	// Agent control switch off refuses enter op=briefing with Grant refusal.
	srv.Hub().SetEnabled(false)
	offResp := mcpRPC(t, srv, tok, "", map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{"name": "enter", "arguments": map[string]any{"op": "briefing"}},
	})
	txt, isErr = callText(t, offResp)
	if !isErr || !strings.Contains(txt, "No Grant on device/* or terminal/*") {
		t.Fatalf("expected agent control Grant refusal, got isErr=%v txt=%s", isErr, txt)
	}
}

func TestWorkspaceAttachedModeAndStdioBridge(t *testing.T) {
	srv, _, tok := setupUnified(t)
	ctx := context.Background()
	if _, err := srv.Engine().Init(ctx, "demo-ws", "Demo Workspace"); err != nil {
		t.Fatalf("Engine.Init: %v", err)
	}

	// Attached workspace exposes 7 core + 12 workspace verbs (no desk/staff).
	listResp := mcpRPC(t, srv, tok, "demo-ws", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	got := toolNames(t, listResp)
	if len(got) != 19 {
		t.Fatalf("expected 19 verbs (7 core + 12 workspace), got %d: %v", len(got), got)
	}
	for _, removed := range []string{"desk", "staff"} {
		for _, n := range got {
			if n == removed {
				t.Fatalf("removed verb %q still exposed in tools/list: %v", removed, got)
			}
		}
	}

	// Write and read a note through the unified MCP door.
	writeResp := mcpRPC(t, srv, tok, "demo-ws", map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "note", "arguments": map[string]any{"op": "write", "path": "general/plan.md", "title": "Plan", "body": "Ship veratheon."}},
	})
	if txt, isErr := callText(t, writeResp); isErr {
		t.Fatalf("note write failed: %s", txt)
	}

	readResp := mcpRPC(t, srv, tok, "demo-ws", map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "note", "arguments": map[string]any{"op": "read", "path": "general/plan.md"}},
	})
	txt, isErr := callText(t, readResp)
	if isErr || !strings.Contains(txt, "Ship veratheon.") {
		t.Fatalf("note read unexpected: isErr=%v txt=%s", isErr, txt)
	}

	// Unknown workspace argument is refused with a fix hint (via server.BuildCall).
	badResp := mcpRPC(t, srv, tok, "demo-ws", map[string]any{
		"jsonrpc": "2.0", "id": 31, "method": "tools/call",
		"params": map[string]any{"name": "note", "arguments": map[string]any{"op": "read", "pth": "general/plan.md"}},
	})
	if txt, isErr := callText(t, badResp); !isErr || !strings.Contains(txt, "does not take") {
		t.Fatalf("expected unknown arg refusal, got isErr=%v txt=%s", isErr, txt)
	}

	// op=help about=<op> returns full help for that op.
	helpResp := mcpRPC(t, srv, tok, "demo-ws", map[string]any{
		"jsonrpc": "2.0", "id": 32, "method": "tools/call",
		"params": map[string]any{"name": "note", "arguments": map[string]any{"op": "help", "about": "write"}},
	})
	if txt, isErr := callText(t, helpResp); isErr || !strings.Contains(txt, "op=write") {
		t.Fatalf("expected note help about=write, got isErr=%v txt=%s", isErr, txt)
	}

	// enter op=briefing includes workspace: demo-ws (attached).
	briefResp := mcpRPC(t, srv, tok, "demo-ws", map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{"name": "enter", "arguments": map[string]any{"op": "briefing"}},
	})
	txt, isErr = callText(t, briefResp)
	if isErr || !strings.Contains(txt, "workspace: demo-ws (attached)") {
		t.Fatalf("workspace briefing unexpected: isErr=%v txt=%s", isErr, txt)
	}

	// Exercise RunStdio bridge end-to-end!
	inLines := strings.Join([]string{
		`{"jsonrpc":"2.0","id":10,"method":"initialize","params":{"protocolVersion":"2025-03-26","clientInfo":{"name":"claude-code","version":"1.0"},"capabilities":{}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"enter","arguments":{"op":"guide","topic":"terminals"}}}`,
	}, "\n") + "\n"
	var outBuf bytes.Buffer
	err := RunStdio(ctx, StdioOptions{
		In:       strings.NewReader(inLines),
		Out:      &outBuf,
		Client:   &http.Client{Transport: handlerRT{h: srv}},
		Endpoint: "http://127.0.0.1:8372/mcp",
		Token:    tok,
	})
	if err != nil && err != io.EOF {
		t.Fatalf("RunStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 RPC responses (init + guide), got %d:\n%s", len(lines), outBuf.String())
	}
	if !strings.Contains(lines[1], "## Terminals") {
		t.Fatalf("expected terminals guide chapter, got: %s", lines[1])
	}
}

func TestKeySendParsing(t *testing.T) {
	if txt, key, ok := ParseKeySend("y+Enter"); !ok || txt != "y" || key != "Enter" {
		t.Fatalf("got %q %q %v", txt, key, ok)
	}
	if txt, key, ok := ParseKeySend("C-c"); !ok || txt != "" || key != "C-c" {
		t.Fatalf("got %q %q %v", txt, key, ok)
	}
	if _, _, ok := ParseKeySend(" leadingspace"); ok {
		t.Fatal("leading space should fail")
	}
	if _, _, ok := ParseKeySend("1234567890123"); ok {
		t.Fatal(">12 chars should fail")
	}
}

func TestFeedbackVerbDedupSecretsAndFireAndForget(t *testing.T) {
	var mu sync.Mutex
	var posted []FeedbackReport
	postedCh := make(chan FeedbackReport, 4)

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			mu.Lock()
			list := append([]FeedbackReport{{
				ID:        "fb_remote01",
				Kind:      "bug",
				Area:      "mobile",
				Title:     "Keyboard hides status line on iOS Safari",
				Status:    "open",
				CreatedAt: "2026-12-24T12:00:00Z",
			}}, posted...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"reports": list})
			return
		}
		if r.Method == http.MethodPost {
			var rep FeedbackReport
			_ = json.NewDecoder(r.Body).Decode(&rep)
			mu.Lock()
			posted = append(posted, rep)
			mu.Unlock()
			postedCh <- rep
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "report": rep})
		}
	}))
	defer remote.Close()

	dir := t.TempDir()
	srv, err := app.New(app.Config{
		ConfigDir: dir,
		Port:      8372,
		HasFixed:  true,
		Build:     app.BuildInfo{ID: "test-fb"},
		Logf:      func(string, ...any) {},
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(srv.Close)
	tok, err := WriteAgentFile(dir, 8372)
	if err != nil {
		t.Fatalf("WriteAgentFile: %v", err)
	}
	u := New(Config{App: srv, HostToken: tok, Version: "test", FeedbackURL: remote.URL, FeedbackClient: remote.Client()})
	srv.SetMCPHandler(u)

	// 1. op=list shows existing remote reports with timestamp.
	listResp := mcpRPC(t, srv, tok, "", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "feedback", "arguments": map[string]any{"op": "list"}},
	})
	txt, isErr := callText(t, listResp)
	if isErr || !strings.Contains(txt, "fb_remote01") || !strings.Contains(txt, "2026-12-24 12:00 UTC") {
		t.Fatalf("unexpected feedback list: isErr=%v txt=%s", isErr, txt)
	}

	// 2. Refuses secret leaks.
	secretResp := mcpRPC(t, srv, tok, "", map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "feedback", "arguments": map[string]any{
			"op":    "create",
			"title": "Auth fails on retry",
			"steps": "Passed key sk-proj-abcdefghijklmnopqrstuvwxyz123456 and got 401",
		}},
	})
	if txt, isErr := callText(t, secretResp); !isErr || !strings.Contains(txt, "NEVER send project data") {
		t.Fatalf("expected secret refusal, got isErr=%v txt=%s", isErr, txt)
	}

	// 3. Refuses likely duplicate of existing remote report.
	dupResp := mcpRPC(t, srv, tok, "", map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "feedback", "arguments": map[string]any{
			"op":    "create",
			"title": "Keyboard hides status line on iOS",
			"steps": "Open mobile browser and tap terminal.",
		}},
	})
	if txt, isErr := callText(t, dupResp); !isErr || !strings.Contains(txt, "fb_remote01") || !strings.Contains(txt, "duplicate_ok=true") {
		t.Fatalf("expected duplicate refusal, got isErr=%v txt=%s", isErr, txt)
	}

	// 4. Valid op=create returns updated list AND fires async POST.
	createResp := mcpRPC(t, srv, tok, "", map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{"name": "feedback", "arguments": map[string]any{
			"op":    "create",
			"kind":  "bug",
			"area":  "mcp",
			"title": "terminal op=read truncates wide lines",
			"steps": "1. Print a 300-column line.\n2. Call terminal op=read.",
		}},
	})
	txt, isErr = callText(t, createResp)
	if isErr || !strings.Contains(txt, "terminal op=read truncates wide lines") || !strings.Contains(txt, "fb_remote01") {
		t.Fatalf("unexpected create response: isErr=%v txt=%s", isErr, txt)
	}
	select {
	case got := <-postedCh:
		if got.Title != "terminal op=read truncates wide lines" || got.Build != "test-fb" || got.Area != "mcp" {
			t.Fatalf("unexpected async POST payload: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for fire-and-forget POST to feedback API")
	}

	// 5. Submitting the exact same bug again is refused locally even before re-fetching.
	dupLocal := mcpRPC(t, srv, tok, "", map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": "tools/call",
		"params": map[string]any{"name": "feedback", "arguments": map[string]any{
			"op":    "create",
			"title": "terminal op=read truncates wide lines",
			"steps": "Same repro.",
		}},
	})
	if txt, isErr := callText(t, dupLocal); !isErr || !strings.Contains(txt, "already submitted") {
		t.Fatalf("expected local duplicate refusal, got isErr=%v txt=%s", isErr, txt)
	}
}
