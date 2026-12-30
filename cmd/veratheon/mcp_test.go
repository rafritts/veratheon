package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpsertAndRemoveJSONMCP(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config", "mcp_config.json")

	// Empty 0-byte file should be handled cleanly.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	changed, err := upsertJSONMCP(path, "/Users/test/.local/bin/veratheon", []string{"mcp"}, false)
	if err != nil || !changed {
		t.Fatalf("first upsert: changed=%v err=%v", changed, err)
	}
	// Idempotent second call.
	changed, err = upsertJSONMCP(path, "/Users/test/.local/bin/veratheon", []string{"mcp"}, false)
	if err != nil || changed {
		t.Fatalf("second upsert should be no-op: changed=%v err=%v", changed, err)
	}

	// Add an unrelated key + another server and verify both are preserved.
	raw, _ := os.ReadFile(path)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["theme"] = "dark"
	doc["mcpServers"].(map[string]any)["other"] = map[string]any{"command": "other-mcp"}
	b, _ := json.MarshalIndent(doc, "", "  ")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}

	changed, err = upsertJSONMCP(path, "/opt/bin/veratheon", []string{"mcp"}, true)
	if err != nil || !changed {
		t.Fatalf("update upsert: changed=%v err=%v", changed, err)
	}
	gotCmd, ok := readMCPClientCommand(mcpClients[1], path)
	if !ok || gotCmd != "/opt/bin/veratheon mcp" {
		t.Fatalf("read command: got %q ok=%v", gotCmd, ok)
	}

	removed, err := removeJSONMCP(path)
	if err != nil || !removed {
		t.Fatalf("remove: removed=%v err=%v", removed, err)
	}
	raw, _ = os.ReadFile(path)
	doc = nil
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["theme"] != "dark" {
		t.Fatalf("unrelated key lost: %#v", doc)
	}
	servers := doc["mcpServers"].(map[string]any)
	if _, exists := servers["veratheon"]; exists {
		t.Fatalf("veratheon should have been removed")
	}
	if _, exists := servers["other"]; !exists {
		t.Fatalf("other MCP server should have been preserved")
	}
}

func TestUpsertAndRemoveCodexTOML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	initial := "model = \"gpt-5\"\n\n[mcp_servers.other]\ncommand = \"other\"\n"
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	changed, err := upsertCodexTOML(path, "/home/u/.local/bin/veratheon", []string{"mcp"})
	if err != nil || !changed {
		t.Fatalf("first codex upsert: changed=%v err=%v", changed, err)
	}
	changed, err = upsertCodexTOML(path, "/home/u/.local/bin/veratheon", []string{"mcp"})
	if err != nil || changed {
		t.Fatalf("second codex upsert should be no-op: changed=%v err=%v", changed, err)
	}

	got, ok := readCodexTOMLCommand(mustRead(t, path))
	if !ok || got != "/home/u/.local/bin/veratheon mcp" {
		t.Fatalf("read codex command: got=%q ok=%v", got, ok)
	}

	// Updating binary path replaces section in place without duplicating it.
	changed, err = upsertCodexTOML(path, "/usr/local/bin/veratheon", []string{"mcp"})
	if err != nil || !changed {
		t.Fatalf("update codex upsert: changed=%v err=%v", changed, err)
	}
	txt := mustRead(t, path)
	if strings.Count(txt, "[mcp_servers.veratheon]") != 1 {
		t.Fatalf("expected single section, got:\n%s", txt)
	}
	if !strings.Contains(txt, "[mcp_servers.other]") || !strings.Contains(txt, `model = "gpt-5"`) {
		t.Fatalf("existing config lost:\n%s", txt)
	}

	removed, err := removeCodexTOML(path)
	if err != nil || !removed {
		t.Fatalf("remove codex: removed=%v err=%v", removed, err)
	}
	txt = mustRead(t, path)
	if strings.Contains(txt, "veratheon") {
		t.Fatalf("expected veratheon section removed:\n%s", txt)
	}
	if !strings.Contains(txt, "[mcp_servers.other]") {
		t.Fatalf("other section lost after remove:\n%s", txt)
	}

	// Trailing comments on section headers must not cause the following section to be deleted.
	commented := "[mcp_servers.veratheon] # managed\ncommand = \"/old/veratheon\"\nargs = [\"mcp\"]\n\n[mcp_servers.keep] # keep this section\ncommand = \"keep-me\"\n"
	if err := os.WriteFile(path, []byte(commented), 0o600); err != nil {
		t.Fatal(err)
	}
	removed, err = removeCodexTOML(path)
	if err != nil || !removed {
		t.Fatalf("remove commented section: removed=%v err=%v", removed, err)
	}
	txt = mustRead(t, path)
	if strings.Contains(txt, "/old/veratheon") {
		t.Fatalf("veratheon section was not removed:\n%s", txt)
	}
	if !strings.Contains(txt, "[mcp_servers.keep]") || !strings.Contains(txt, `command = "keep-me"`) {
		t.Fatalf("following commented section was clobbered:\n%s", txt)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
