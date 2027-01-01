package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveCodexTOMLRemovesSubtables(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	src := strings.Join([]string{
		`model = "o3"`,
		"",
		"[mcp_servers.veratheon]",
		`command = "/usr/local/bin/veratheon"`,
		`args = ["mcp"]`,
		"",
		"[mcp_servers.veratheon.env]",
		`FOO = "bar"`,
		"",
		"[mcp_servers.other]",
		`command = "other"`,
		"",
	}, "\n")
	if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	changed, err := removeCodexTOML(p)
	if err != nil || !changed {
		t.Fatalf("removeCodexTOML: changed=%v err=%v", changed, err)
	}
	got, _ := os.ReadFile(p)
	s := string(got)
	if strings.Contains(s, "veratheon") {
		t.Fatalf("expected veratheon table and subtable removed, got:\n%s", s)
	}
	if !strings.Contains(s, "[mcp_servers.other]") {
		t.Fatalf("expected other table preserved, got:\n%s", s)
	}
}

func TestUpsertJSONMCPPreservesExtraKeysAndNumbers(t *testing.T) {
	p := filepath.Join(t.TempDir(), "claude.json")
	src := `{"bigNum": 9007199254740993, "mcpServers": {"veratheon": {"command": "/old", "args": ["mcp"], "env": {"KEEP": "1"}}}}`
	if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	changed, err := upsertJSONMCP(p, "/new/veratheon", []string{"mcp"}, true)
	if err != nil || !changed {
		t.Fatalf("upsertJSONMCP: changed=%v err=%v", changed, err)
	}
	got, _ := os.ReadFile(p)
	s := string(got)
	if !strings.Contains(s, "9007199254740993") {
		t.Fatalf("expected 64-bit integer precision preserved, got:\n%s", s)
	}
	if !strings.Contains(s, `"KEEP": "1"`) {
		t.Fatalf("expected user env key preserved, got:\n%s", s)
	}
}
