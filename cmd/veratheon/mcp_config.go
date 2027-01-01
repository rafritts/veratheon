package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func configureMCPClient(c mcpClientSpec, path, bin string, mcpArgs []string) (bool, error) {
	if c.Format == "toml" {
		return upsertCodexTOML(path, bin, mcpArgs)
	}
	return upsertJSONMCP(path, bin, mcpArgs, c.IncludeStd)
}

func removeMCPClient(c mcpClientSpec, path string) (bool, error) {
	if c.Format == "toml" {
		return removeCodexTOML(path)
	}
	return removeJSONMCP(path)
}

func readMCPClientCommand(c mcpClientSpec, path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return "", false
	}
	if c.Format == "toml" {
		return readCodexTOMLCommand(string(data))
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return "", false
	}
	servers, _ := root["mcpServers"].(map[string]any)
	entry, _ := servers["veratheon"].(map[string]any)
	if entry == nil {
		return "", false
	}
	cmd, _ := entry["command"].(string)
	if cmd == "" {
		return "", false
	}
	parts := []string{cmd}
	if rawArgs, ok := entry["args"].([]any); ok {
		for _, a := range rawArgs {
			if s, ok := a.(string); ok {
				parts = append(parts, s)
			}
		}
	}
	return strings.Join(parts, " "), true
}

func upsertJSONMCP(path, bin string, mcpArgs []string, includeType bool) (bool, error) {
	root := map[string]any{}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return false, rerr
		}
		if len(bytes.TrimSpace(data)) > 0 {
			dec := json.NewDecoder(bytes.NewReader(data))
			dec.UseNumber()
			if err := dec.Decode(&root); err != nil {
				return false, fmt.Errorf("invalid JSON: %w", err)
			}
		}
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		servers = map[string]any{}
	}
	cur, hasCur := servers["veratheon"].(map[string]any)
	if hasCur && jsonEntryMatches(cur, bin, mcpArgs, includeType) {
		return false, nil
	}
	want := map[string]any{}
	if hasCur {
		for k, v := range cur {
			want[k] = v
		}
	}
	want["command"] = bin
	want["args"] = mcpArgs
	if includeType {
		want["type"] = "stdio"
	}
	servers["veratheon"] = want
	root["mcpServers"] = servers
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return false, err
	}
	out = append(out, '\n')
	if err := writeFileAtomic(path, out, mode); err != nil {
		return false, err
	}
	return true, nil
}

func jsonEntryMatches(cur map[string]any, bin string, mcpArgs []string, includeType bool) bool {
	if cmd, _ := cur["command"].(string); cmd != bin {
		return false
	}
	if includeType {
		if typ, _ := cur["type"].(string); typ != "stdio" {
			return false
		}
	}
	rawArgs, ok := cur["args"].([]any)
	if !ok || len(rawArgs) != len(mcpArgs) {
		return false
	}
	got := make([]string, len(rawArgs))
	for i, a := range rawArgs {
		s, ok := a.(string)
		if !ok {
			return false
		}
		got[i] = s
	}
	return slices.Equal(got, mcpArgs)
}

func removeJSONMCP(path string) (bool, error) {
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return false, nil
	}
	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return false, fmt.Errorf("invalid JSON: %w", err)
	}
	servers, _ := root["mcpServers"].(map[string]any)
	if servers == nil {
		return false, nil
	}
	if _, exists := servers["veratheon"]; !exists {
		return false, nil
	}
	delete(servers, "veratheon")
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return false, err
	}
	out = append(out, '\n')
	if err := writeFileAtomic(path, out, st.Mode().Perm()); err != nil {
		return false, err
	}
	return true, nil
}

func formatCodexSection(bin string, mcpArgs []string) string {
	quoted := make([]string, len(mcpArgs))
	for i, a := range mcpArgs {
		quoted[i] = strconv.Quote(a)
	}
	return fmt.Sprintf("[mcp_servers.veratheon]\ncommand = %s\nargs = [%s]\n", strconv.Quote(bin), strings.Join(quoted, ", "))
}

func stripTOMLComment(line string) string {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inDouble {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		switch c {
		case '"':
			inDouble = true
		case '\'':
			inSingle = true
		case '#':
			return line[:i]
		}
	}
	return line
}

func findTOMLSection(lines []string, header string) (start, end int) {
	start = -1
	for i, line := range lines {
		trim := strings.TrimSpace(stripTOMLComment(line))
		if start < 0 {
			if trim == header {
				start = i
			}
			continue
		}
		if strings.HasPrefix(trim, "[") && strings.HasSuffix(trim, "]") {
			return start, i
		}
	}
	if start >= 0 {
		return start, len(lines)
	}
	return -1, -1
}

func readCodexTOMLCommand(src string) (string, bool) {
	lines := strings.Split(src, "\n")
	start, end := findTOMLSection(lines, "[mcp_servers.veratheon]")
	if start < 0 {
		return "", false
	}
	var cmd string
	var args []string
	for _, line := range lines[start+1 : end] {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "command") {
			if _, val, ok := strings.Cut(trim, "="); ok {
				if u, err := strconv.Unquote(strings.TrimSpace(val)); err == nil {
					cmd = u
				}
			}
		} else if strings.HasPrefix(trim, "args") {
			if _, val, ok := strings.Cut(trim, "="); ok {
				var parsed []string
				if json.Unmarshal([]byte(strings.TrimSpace(val)), &parsed) == nil {
					args = parsed
				}
			}
		}
	}
	if cmd == "" {
		return "", false
	}
	return strings.TrimSpace(cmd + " " + strings.Join(args, " ")), true
}

func upsertCodexTOML(path, bin string, mcpArgs []string) (bool, error) {
	mode := os.FileMode(0o600)
	var existing string
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return false, rerr
		}
		existing = string(data)
	}
	section := formatCodexSection(bin, mcpArgs)
	lines := strings.Split(existing, "\n")
	start, end := findTOMLSection(lines, "[mcp_servers.veratheon]")
	var next string
	if start >= 0 {
		cur := strings.TrimSpace(strings.Join(lines[start:end], "\n")) + "\n"
		if cur == section {
			return false, nil
		}
		before := strings.TrimRight(strings.Join(lines[:start], "\n"), "\n")
		after := strings.TrimLeft(strings.Join(lines[end:], "\n"), "\n")
		var parts []string
		if before != "" {
			parts = append(parts, before)
		}
		parts = append(parts, strings.TrimRight(section, "\n"))
		if after != "" {
			parts = append(parts, after)
		}
		next = strings.Join(parts, "\n\n") + "\n"
	} else {
		trimmed := strings.TrimRight(existing, "\n")
		if trimmed == "" {
			next = section
		} else {
			next = trimmed + "\n\n" + section
		}
	}
	if err := writeFileAtomic(path, []byte(next), mode); err != nil {
		return false, err
	}
	return true, nil
}

func findTOMLSectionPrefix(lines []string, prefix string) (start, end int) {
	start = -1
	for i, line := range lines {
		trim := strings.TrimSpace(stripTOMLComment(line))
		if start < 0 {
			if trim == "["+prefix+"]" || (strings.HasPrefix(trim, "["+prefix+".") && strings.HasSuffix(trim, "]")) {
				start = i
			}
			continue
		}
		if strings.HasPrefix(trim, "[") && strings.HasSuffix(trim, "]") {
			return start, i
		}
	}
	if start >= 0 {
		return start, len(lines)
	}
	return -1, -1
}

func removeCodexTOML(path string) (bool, error) {
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	lines := strings.Split(string(data), "\n")
	removed := false
	for {
		start, end := findTOMLSectionPrefix(lines, "mcp_servers.veratheon")
		if start < 0 {
			break
		}
		removed = true
		before := strings.TrimRight(strings.Join(lines[:start], "\n"), "\n")
		after := strings.TrimLeft(strings.Join(lines[end:], "\n"), "\n")
		switch {
		case before != "" && after != "":
			lines = strings.Split(before+"\n\n"+after, "\n")
		case before != "":
			lines = strings.Split(before, "\n")
		case after != "":
			lines = strings.Split(after, "\n")
		default:
			lines = nil
		}
	}
	if !removed {
		return false, nil
	}
	next := ""
	if len(lines) > 0 {
		joined := strings.TrimSpace(strings.Join(lines, "\n"))
		if joined != "" {
			next = joined + "\n"
		}
	}
	if err := writeFileAtomic(path, []byte(next), st.Mode().Perm()); err != nil {
		return false, err
	}
	return true, nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".veratheon-mcp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
