package unified

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

const (
	stdioCallTimeout  = 135 * time.Second
	stdioMaxLineBytes = 16 * 1024 * 1024
	stdioMaxInFlight  = 16
)

// StdioOptions configures the `veratheon mcp` stdio bridge.
type StdioOptions struct {
	ConfigDir string
	In        io.Reader
	Out       io.Writer
	Client    *http.Client
	Endpoint  string // optional override (tests)
	Token     string // optional override (tests)
}

type stdioEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  struct {
		RequestID  json.RawMessage `json:"requestId"`
		ClientInfo struct {
			Name string `json:"name"`
		} `json:"clientInfo"`
	} `json:"params"`
}

// RunStdio bridges newline-delimited MCP JSON-RPC on stdin/stdout to this host's
// unified Streamable HTTP MCP server at POST /mcp. Requests dispatch concurrently
// so long-polling calls (such as ask op=answer) never block pings, cancellations,
// or parallel tool calls.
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

	var (
		outMu      sync.Mutex
		stateMu    sync.Mutex
		clientName string
		inFlight   = map[string]context.CancelFunc{}
		sem        = make(chan struct{}, stdioMaxInFlight)
		wg         sync.WaitGroup
	)
	writeLine := func(b []byte) {
		outMu.Lock()
		_, _ = out.Write(append(b, '\n'))
		outMu.Unlock()
	}
	writeErr := func(id json.RawMessage, code int, msg string) {
		outMu.Lock()
		writeRPCError(out, id, code, msg)
		outMu.Unlock()
	}

	rd := bufio.NewReaderSize(in, 64*1024)
	for {
		rawLine, rerr := readStdioLine(rd, stdioMaxLineBytes)
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			if errors.Is(rerr, errLineTooLong) {
				writeErr(nil, -32600, "JSON-RPC line exceeded 16 MiB bridge limit.")
				continue
			}
			wg.Wait()
			return rerr
		}
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}

		isBatch := strings.HasPrefix(line, "[")
		var env stdioEnvelope
		if !isBatch {
			_ = json.Unmarshal([]byte(line), &env)
			if env.Method == "initialize" && env.Params.ClientInfo.Name != "" {
				stateMu.Lock()
				clientName = sanitizeHeaderValue(env.Params.ClientInfo.Name)
				stateMu.Unlock()
			}
			if env.Method == "notifications/cancelled" {
				if key := canonicalID(env.Params.RequestID); key != "" {
					stateMu.Lock()
					cancel := inFlight[key]
					stateMu.Unlock()
					if cancel != nil {
						cancel()
					}
				}
				continue
			}
		}

		isNotification := !isBatch && (len(env.ID) == 0 || string(env.ID) == "null")
		stateMu.Lock()
		cName := clientName
		stateMu.Unlock()

		reqCtx, cancel := context.WithCancel(ctx)
		idKey := ""
		if !isBatch && !isNotification {
			idKey = canonicalID(env.ID)
			if idKey != "" {
				stateMu.Lock()
				inFlight[idKey] = cancel
				stateMu.Unlock()
			}
		}

		if !isBatch && env.Method == "initialize" {
			dispatchStdioCall(reqCtx, opts, client, line, env.ID, cName, isNotification, writeLine, writeErr)
			if idKey != "" {
				stateMu.Lock()
				delete(inFlight, idKey)
				stateMu.Unlock()
			}
			cancel()
			continue
		}

		sem <- struct{}{}
		wg.Add(1)
		go func(payload string, id json.RawMessage, key, cName string, notif bool) {
			defer func() {
				if key != "" {
					stateMu.Lock()
					delete(inFlight, key)
					stateMu.Unlock()
				}
				cancel()
				<-sem
				wg.Done()
			}()
			dispatchStdioCall(reqCtx, opts, client, payload, id, cName, notif, writeLine, writeErr)
		}(line, env.ID, idKey, cName, isNotification)
	}
	wg.Wait()
	return nil
}

func dispatchStdioCall(
	ctx context.Context,
	opts StdioOptions,
	client *http.Client,
	line string,
	id json.RawMessage,
	clientName string,
	isNotification bool,
	writeLine func([]byte),
	writeErr func(json.RawMessage, int, string),
) {
	endpoint, token, err := resolveBridgeTarget(opts)
	if err != nil {
		if !isNotification {
			writeErr(id, -32000, err.Error())
		}
		return
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(line))
	if err != nil {
		if !isNotification {
			writeErr(id, -32000, err.Error())
		}
		return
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
		if isNotification || errors.Is(ctx.Err(), context.Canceled) {
			return
		}
		if isTimeoutErr(err) {
			writeErr(id, -32000, "Veratheon request timed out before answering. Check `veratheon status` or retry.")
			return
		}
		writeErr(id, -32000, "Veratheon is not answering on this host. Is it running? (veratheon status)")
		return
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
	_ = resp.Body.Close()
	if rerr != nil || len(body) > 8*1024*1024 {
		if !isNotification {
			writeErr(id, -32000, "Could not read response from Veratheon.")
		}
		return
	}

	if isNotification || resp.StatusCode == http.StatusAccepted || len(bytes.TrimSpace(body)) == 0 {
		return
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
		writeErr(id, -32000, msg)
		return
	}
	var compacted bytes.Buffer
	if json.Compact(&compacted, bytes.TrimSpace(body)) == nil {
		writeLine(compacted.Bytes())
	} else {
		writeErr(id, -32000, "Veratheon returned an invalid JSON-RPC payload.")
	}
}

var errLineTooLong = obs.E(obs.TooLarge, "line too long", nil)

func readStdioLine(rd *bufio.Reader, maxBytes int) (string, error) {
	var buf bytes.Buffer
	tooLong := false
	for {
		chunk, err := rd.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			if !tooLong {
				if buf.Len()+len(chunk) > maxBytes {
					tooLong = true
					buf.Reset()
				} else {
					buf.Write(chunk)
				}
			}
			continue
		}
		if len(chunk) > 0 && !tooLong {
			if buf.Len()+len(chunk) > maxBytes {
				tooLong = true
				buf.Reset()
			} else {
				buf.Write(chunk)
			}
		}
		if tooLong {
			return "", errLineTooLong
		}
		if err != nil {
			if errors.Is(err, io.EOF) && buf.Len() > 0 {
				return buf.String(), nil
			}
			return "", err
		}
		return buf.String(), nil
	}
}

func canonicalID(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	return string(trimmed)
}

func isTimeoutErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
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
