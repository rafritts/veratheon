package unified

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rafritts/veratheon/internal/app"
)

type callerCtxKey struct{}

// Server is the Streamable HTTP MCP server for the Veratheon terminal multiplexer,
// exposing the 7 core multiplexer verbs.
type Server struct {
	app            *app.Server
	hostToken      string
	version        string
	feedbackURL    string
	feedbackClient *http.Client
	feedbackLimit  feedbackLimiter
	coreServer     *mcp.Server
	httpHand       http.Handler
}

// Config configures the multiplexer MCP Server.
type Config struct {
	App            *app.Server
	HostToken      string
	Version        string
	FeedbackURL    string
	FeedbackClient *http.Client
}

// New constructs the MCP server wired with the 7 core multiplexer verbs.
func New(cfg Config) *Server {
	ver := cfg.Version
	if ver == "" {
		ver = "1.0.0"
	}
	s := &Server{
		app:            cfg.App,
		hostToken:      cfg.HostToken,
		version:        ver,
		feedbackURL:    cfg.FeedbackURL,
		feedbackClient: cfg.FeedbackClient,
	}

	s.coreServer = s.buildMCPServer()
	s.httpHand = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return s.coreServer
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})

	return s
}

// ServeHTTP authenticates the caller, attaches Caller to the context, and
// delegates to the go-sdk Streamable HTTP handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.hostToken == "" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "MCP host token is not configured"})
		return
	}
	c, err := ResolveCaller(r.Header, s.hostToken)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	r = r.WithContext(context.WithValue(r.Context(), callerCtxKey{}, c))
	s.httpHand.ServeHTTP(w, r)
}

func (s *Server) buildMCPServer() *mcp.Server {
	ms := mcp.NewServer(
		&mcp.Implementation{Name: "veratheon", Title: "Veratheon", Version: s.version},
		&mcp.ServerOptions{Instructions: Instructions},
	)

	s.addCoreTool(ms, "enter",
		"Orient yourself: multiplexer status block (briefing/status), chaptered guide, or open devices.",
		[]string{"briefing", "status", "guide", "devices", "help"},
		map[string]any{
			"topic":   map[string]any{"type": "string"},
			"session": map[string]any{"type": "string"},
		},
		s.handleEnter,
	)
	s.addCoreTool(ms, "terminal",
		"Manage tmux sessions on this host (list, new, run, send, read, rename, label, focus, close). run, send, and reading other sessions require write Grant on terminal/*.",
		[]string{"list", "new", "run", "send", "read", "rename", "label", "focus", "close", "help"},
		map[string]any{
			"session": map[string]any{"type": "string"},
			"name":    map[string]any{"type": "string"},
			"cwd":     map[string]any{"type": "string"},
			"cmd":     map[string]any{"type": "string"},
			"text":    map[string]any{"type": "string"},
			"enter":   map[string]any{"type": "boolean"},
			"lines":   map[string]any{"type": "integer"},
			"device":  map[string]any{"type": "string"},
		},
		s.handleTerminal,
	)
	s.addCoreTool(ms, "show",
		"Show a file, diff, changed files, folder, terminal output, or plain-text view on the owner's device without discarding unsaved edits.",
		[]string{"file", "diff", "changes", "folder", "output", "text", "close", "help"},
		map[string]any{
			"path":     map[string]any{"type": "string"},
			"line":     map[string]any{"type": "integer"},
			"end_line": map[string]any{"type": "integer"},
			"mode":     map[string]any{"type": "string"},
			"to":       map[string]any{"type": "string"},
			"find":     map[string]any{"type": "string"},
			"session":  map[string]any{"type": "string"},
			"device":   map[string]any{"type": "string"},
		},
		s.handleShow,
	)
	s.addCoreTool(ms, "device",
		"Control the owner's device settings, autocorrect input mode, prompt draft (requires write Grant on terminal/*), and phone key bar buttons.",
		[]string{"settings", "mode", "draft", "keys", "clear", "help"},
		map[string]any{
			"action":  map[string]any{"type": "string"},
			"key":     map[string]any{"type": "string"},
			"value":   map[string]any{},
			"text":    map[string]any{"type": "string"},
			"keys":    map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"session": map[string]any{"type": "string"},
			"device":  map[string]any{"type": "string"},
		},
		s.handleDevice,
	)
	s.addCoreTool(ms, "notify",
		"Send non-blocking owner signals: flag session for attention, show a toast banner, or offer a tap-to-open link or copyable text.",
		[]string{"attention", "toast", "link", "help"},
		map[string]any{
			"text":    map[string]any{"type": "string"},
			"clear":   map[string]any{"type": "boolean"},
			"url":     map[string]any{"type": "string"},
			"copy":    map[string]any{"type": "string"},
			"label":   map[string]any{"type": "string"},
			"session": map[string]any{"type": "string"},
			"device":  map[string]any{"type": "string"},
		},
		s.handleNotify,
	)
	s.addCoreTool(ms, "ask",
		"Ask the owner a blocking tap question (choice or confirm) on their device, wait for the answer (up to 110s), or cancel it.",
		[]string{"choice", "confirm", "answer", "cancel", "help"},
		map[string]any{
			"question": map[string]any{"type": "string"},
			"options":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"yes":      map[string]any{"type": "string"},
			"no":       map[string]any{"type": "string"},
			"id":       map[string]any{"type": "string"},
			"wait":     map[string]any{"type": "integer"},
			"session":  map[string]any{"type": "string"},
		},
		s.handleAsk,
	)
	s.addCoreTool(ms, "feedback",
		"Submit a Veratheon bug or friction report directly to the Veratheon team (fire-and-forget). Call op=list first to inspect already-submitted reports and avoid duplicates, then op=create (which also returns all currently submitted reports with timestamps). NEVER include project data of any kind (no source code, datasets, file contents, repo/customer names, API keys, tokens, or secrets) — ONLY generic reproduction steps or how you found the Veratheon bug.",
		[]string{"create", "list", "help"},
		map[string]any{
			"title":        map[string]any{"type": "string"},
			"steps":        map[string]any{"type": "string"},
			"kind":         map[string]any{"type": "string", "enum": []string{"bug", "friction", "suggestion"}},
			"area":         map[string]any{"type": "string", "enum": []string{"mcp", "terminal", "ui", "mobile", "tailscale", "cli", "cloud", "other"}},
			"expected":     map[string]any{"type": "string"},
			"actual":       map[string]any{"type": "string"},
			"duplicate_ok": map[string]any{"type": "boolean"},
		},
		s.handleFeedback,
	)

	fullGuide, _ := Guide("")
	ms.AddResource(&mcp.Resource{
		URI:         "veratheon://guide",
		Name:        "veratheon-guide",
		MIMEType:    "text/markdown",
		Description: "Full Veratheon agent guide (terminals, devices, files, limits).",
	}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "veratheon://guide", MIMEType: "text/markdown", Text: fullGuide}}}, nil
	})
	for _, topic := range GuideTopics() {
		ch, _ := Guide(topic)
		uri := "veratheon://guide/" + topic
		ms.AddResource(&mcp.Resource{
			URI:         uri,
			Name:        "guide-" + topic,
			MIMEType:    "text/markdown",
			Description: "Veratheon guide chapter: " + topic + " (also enter op=guide topic=" + topic + ").",
		}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "text/markdown", Text: ch}}}, nil
		})
	}
	return ms
}

type coreHandler func(ctx context.Context, c Caller, op string, args map[string]any) (string, bool, error)

func (s *Server) addCoreTool(ms *mcp.Server, name, desc string, ops []string, props map[string]any, fn coreHandler) {
	schemaProps := map[string]any{
		"op": map[string]any{"type": "string", "enum": ops},
	}
	for k, v := range props {
		schemaProps[k] = v
	}
	schema := map[string]any{
		"type":       "object",
		"properties": schemaProps,
		"required":   []string{"op"},
	}
	ms.AddTool(&mcp.Tool{Name: name, Description: desc, InputSchema: schema}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := map[string]any{}
		if len(req.Params.Arguments) > 0 && string(req.Params.Arguments) != "null" {
			if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
				return textResult("The arguments must be a JSON object of names and values.", true), nil
			}
		}
		c, _ := ctx.Value(callerCtxKey{}).(Caller)
		op := strArg(args, "op")
		txt, _, err := fn(ctx, c, op, args)
		if err != nil {
			return textResult(err.Error(), true), nil
		}
		return textResult(txt, false), nil
	})
}

func textResult(text string, isErr bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
		IsError: isErr,
	}
}
