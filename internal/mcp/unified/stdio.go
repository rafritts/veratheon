package unified

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const stdioCallTimeout = 135 * time.Second

// StdioOptions configures the `veratheon mcp` stdio bridge.
type StdioOptions struct {
	ConfigDir string
	In        io.Reader
	Out       io.Writer
	Client    *http.Client
	Endpoint  string // optional override (tests)
	Token     string // optional override (tests)
}

// RunStdio bridges newline-delimited MCP JSON-RPC on stdin/stdout to this host's
// unified Streamable HTTP MCP server at POST /mcp.
func RunStdio(ctx context.Context, opts StdioOptions) error {
	in := opts.In
	if in == nil {
		in = os.Stdin
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: stdioCallTimeout}
	}

	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	clientName := ""

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		isBatch := strings.HasPrefix(line, "[")
		var env struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  struct {
				ClientInfo struct {
					Name string `json:"name"`
				} `json:"clientInfo"`
			} `json:"params"`
		}
		if !isBatch {
			_ = json.Unmarshal([]byte(line), &env)
			if env.Method == "initialize" && env.Params.ClientInfo.Name != "" {
				clientName = sanitizeHeaderValue(env.Params.ClientInfo.Name)
			}
		}
		isNotification := !isBatch && (len(env.ID) == 0 || string(env.ID) == "null")

		endpoint, token, err := resolveBridgeTarget(opts)
		if err != nil {
			if !isNotification {
				writeRPCError(out, env.ID, -32000, err.Error())
			}
			continue
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(line))
		if err != nil {
			if !isNotification {
				writeRPCError(out, env.ID, -32000, err.Error())
			}
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+token)
		if v := EnvSession(); v != "" {
			req.Header.Set("X-Veratheon-Session", v)
		}
		if v := EnvSessionToken(); v != "" {
			req.Header.Set("X-Veratheon-Session-Token", v)
		}
		if v := os.Getenv("TMUX"); v != "" {
			req.Header.Set("X-Veratheon-Tmux", v)
		}
		if v := os.Getenv("TMUX_PANE"); v != "" {
			req.Header.Set("X-Veratheon-Pane", v)
		}
		if clientName != "" {
			req.Header.Set("X-Veratheon-Client", clientName)
		}

		resp, err := client.Do(req)
		if err != nil {
			if !isNotification {
				writeRPCError(out, env.ID, -32000, "Veratheon is not answering on this host. Is it running? (veratheon status)")
			}
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
		_ = resp.Body.Close()
		if rerr != nil || len(body) > 8*1024*1024 {
			if !isNotification {
				writeRPCError(out, env.ID, -32000, "Could not read response from Veratheon.")
			}
			continue
		}

		if isNotification || resp.StatusCode == http.StatusAccepted || len(bytes.TrimSpace(body)) == 0 {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			var errObj struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(body, &errObj)
			msg := errObj.Error
			if msg == "" {
				msg = fmt.Sprintf("Veratheon answered HTTP %d", resp.StatusCode)
			}
			writeRPCError(out, env.ID, -32000, msg)
			continue
		}
		// Flatten to single JSON-RPC line on stdout.
		var compacted bytes.Buffer
		if json.Compact(&compacted, bytes.TrimSpace(body)) == nil {
			_, _ = out.Write(append(compacted.Bytes(), '\n'))
		} else {
			writeRPCError(out, env.ID, -32000, "Veratheon returned an invalid JSON-RPC payload.")
		}
	}
	return sc.Err()
}

func sanitizeHeaderValue(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if r >= 0x20 && r != 0x7f {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if len(s) > 128 {
		s = s[:128]
	}
	return s
}

func resolveBridgeTarget(opts StdioOptions) (string, string, error) {
	if opts.Endpoint != "" {
		return opts.Endpoint, opts.Token, nil
	}
	if ep := strings.TrimSpace(os.Getenv("VERATHEON_MCP_ENDPOINT")); ep != "" {
		return ep, strings.TrimSpace(os.Getenv("VERATHEON_MCP_TOKEN")), nil
	}
	cred, err := ReadAgentFile(opts.ConfigDir)
	if err != nil {
		return "", "", err
	}
	return fmt.Sprintf("http://127.0.0.1:%d/mcp", cred.Port), cred.Token, nil
}

func writeRPCError(w io.Writer, id json.RawMessage, code int, msg string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": msg},
	})
	_, _ = w.Write(append(b, '\n'))
}
