package unified

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rafritts/veratheon/internal/app"
	vmcp "github.com/rafritts/veratheon/internal/mcp"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/doc"
	"github.com/rafritts/veratheon/internal/mcp/library"
	mcpserver "github.com/rafritts/veratheon/internal/mcp/server"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/workspace"
)

type callerCtxKey struct{}

// Server is the unified Streamable HTTP MCP server for Veratheon.
// Callers without an attached workspace see only the 6 core multiplexer verbs;
// callers with an attached workspace see all 6 core verbs plus the Veratheon
// workspace verbs seamlessly in one MCP session.
type Server struct {
	app            *app.Server
	hostToken      string
	version        string
	feedbackURL    string
	feedbackClient *http.Client
	wsVerbs        map[string]verb.Verb
	coreServer     *mcp.Server
	fullServer     *mcp.Server
	httpHand       http.Handler
}

// Config configures the unified MCP Server.
type Config struct {
	App            *app.Server
	HostToken      string
	Version        string
	FeedbackURL    string
	FeedbackClient *http.Client
}

// New constructs the unified MCP server and wires both the 6 core multiplexer
// verbs and (when localws is enabled) all Veratheon workspace verbs.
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
		wsVerbs:        map[string]verb.Verb{},
	}

	if eng := cfg.App.Engine(); eng != nil {
		all := vmcp.Verbs(eng.ConfirmKey, library.Config{
			Copies: eng.Store,
		}, doc.Config{Blobs: eng.Blobs})
		for _, v := range all {
			s.wsVerbs[v.Name] = v
		}
	}

	s.coreServer = s.buildMCPServer(false)
	s.fullServer = s.buildMCPServer(true)

	s.httpHand = mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		if c, ok := r.Context().Value(callerCtxKey{}).(Caller); ok && c.HasWorkspace() && len(s.wsVerbs) > 0 {
			return s.fullServer
		}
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
	c, err := ResolveCaller(r.Header, s.hostToken, s.app.Engine())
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

func (s *Server) buildMCPServer(includeWorkspace bool) *mcp.Server {
	ms := mcp.NewServer(
		&mcp.Implementation{Name: "veratheon", Title: "Veratheon", Version: s.version},
		&mcp.ServerOptions{Instructions: Instructions},
	)

	// 6 Core multiplexer verbs (always exposed).
	s.addCoreTool(ms, "enter",
		"Orient yourself: unified status block (briefing/status), chaptered guide, or open devices.",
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
		"Show a file, diff, changed files, folder, terminal output, plain-text view, or workspace #ref on the owner's device without discarding unsaved edits.",
		[]string{"file", "diff", "changes", "folder", "output", "text", "ref", "close", "help"},
		map[string]any{
			"path":     map[string]any{"type": "string"},
			"line":     map[string]any{"type": "integer"},
			"end_line": map[string]any{"type": "integer"},
			"mode":     map[string]any{"type": "string"},
			"to":       map[string]any{"type": "string"},
			"find":     map[string]any{"type": "string"},
			"ref":      map[string]any{"type": "string"},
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
		"Send non-blocking owner signals: flag session for attention, show a toast banner, or offer a tap-to-open link, copyable text, or workspace #ref.",
		[]string{"attention", "toast", "link", "help"},
		map[string]any{
			"text":    map[string]any{"type": "string"},
			"clear":   map[string]any{"type": "boolean"},
			"url":     map[string]any{"type": "string"},
			"copy":    map[string]any{"type": "string"},
			"ref":     map[string]any{"type": "string"},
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
			"area":         map[string]any{"type": "string", "enum": []string{"mcp", "terminal", "ui", "mobile", "tailscale", "workspace", "cli", "cloud", "other"}},
			"expected":     map[string]any{"type": "string"},
			"actual":       map[string]any{"type": "string"},
			"duplicate_ok": map[string]any{"type": "boolean"},
		},
		s.handleFeedback,
	)

	// Workspace verbs (exposed dynamically when a workspace is attached).
	if includeWorkspace {
		wsOrder := []string{"look", "find", "note", "doc", "source", "record", "comment", "issue", "queue", "library", "watch", "batch"}
		for _, name := range wsOrder {
			if v, ok := s.wsVerbs[name]; ok {
				s.addWorkspaceTool(ms, v)
			}
		}
	}

	// Guide resources.
	fullGuide, _ := Guide("")
	ms.AddResource(&mcp.Resource{
		URI:         "veratheon://guide",
		Name:        "veratheon-guide",
		MIMEType:    "text/markdown",
		Description: "Full Veratheon agent guide (terminals, devices, files, workspace, queues, limits).",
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

func (s *Server) addWorkspaceTool(ms *mcp.Server, v verb.Verb) {
	ops := make([]string, 0, len(v.Ops)+1)
	props := map[string]any{}
	for _, o := range v.Ops {
		ops = append(ops, o.Name)
		for _, a := range o.Args {
			if _, ok := props[a.Name]; ok {
				continue
			}
			p := map[string]any{"type": string(a.Type)}
			if a.Type == verb.List {
				p["items"] = map[string]any{}
			}
			props[a.Name] = p
		}
	}
	ops = append(ops, "help")
	props["op"] = map[string]any{"type": "string", "enum": ops}
	for _, a := range verb.Universal {
		if _, ok := props[a.Name]; !ok {
			props[a.Name] = map[string]any{"type": string(a.Type)}
		}
	}
	schema := map[string]any{"type": "object", "properties": props, "required": []string{"op"}}
	ms.AddTool(&mcp.Tool{Name: v.Name, Description: v.Summary, InputSchema: schema}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := map[string]any{}
		if len(req.Params.Arguments) > 0 && string(req.Params.Arguments) != "null" {
			if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
				return textResult("The arguments must be a JSON object.", true), nil
			}
		}
		c, _ := ctx.Value(callerCtxKey{}).(Caller)
		opName := strArg(args, "op")
		txt, err := s.callWorkspaceVerb(ctx, c, v.Name, opName, args)
		if err != nil {
			return textResult(err.Error(), true), nil
		}
		return textResult(txt, false), nil
	})
}

func (s *Server) callWorkspaceVerb(ctx context.Context, c Caller, verbName, opName string, raw map[string]any) (string, error) {
	if err := s.requireAgentControl(); err != nil {
		return "", err
	}
	v, ok := s.wsVerbs[verbName]
	if !ok {
		return "", obs.E(obs.BadRequest, fmt.Sprintf("Unknown workspace verb %q.", verbName), nil)
	}
	if opName == "" || opName == "help" {
		ans, _ := mcpserver.Help(v, raw)
		if ans.Refused() {
			return "", obs.E(ans.Code(), ans.Render(), nil)
		}
		return ans.Render(), nil
	}
	if !c.HasWorkspace() || s.app.Engine() == nil {
		return "", obs.E(obs.NotFound, "No Veratheon workspace is attached.", nil)
	}
	built, refusal, _ := mcpserver.BuildCall(v, opName, raw, s.wsVerbs)
	if refusal != nil {
		return "", obs.E(refusal.Code(), refusal.Render(), nil)
	}
	ans := s.runWorkspaceOp(ctx, c, v, built, raw)
	if ans.Refused() {
		return "", obs.E(ans.Code(), ans.Render(), nil)
	}
	return ans.Render(), nil
}

func (s *Server) runWorkspaceOp(ctx context.Context, c Caller, v verb.Verb, built mcpserver.BuiltCall, raw map[string]any) answer.Answer {
	eng := s.app.Engine()
	wop := verb.WorkspaceOp(v, built.Op, built.Work)
	waiter := verb.Waiter{Now: time.Now, Sleep: verb.Sleep}
	var check func(context.Context, workspace.Request) answer.Answer
	if rop, ok := verb.ReadyOp(v, built.Op, built.Work); ok {
		check = func(ctx context.Context, req workspace.Request) answer.Answer {
			return eng.Service.Do(ctx, req, rop)
		}
	}
	return waiter.Run(ctx, built.Work.Wait, workspace.Request{
		WorkspaceID: c.WorkspaceID,
		Credential:  workspace.Credential{},
		Verb:        v.Name,
		Op:          built.Op.Name,
		RequestID:   built.RequestID,
		DryRun:      built.DryRun,
		Why:         built.Why,
		Target:      built.Work.Target,
		Args:        raw,
	}, func(ctx context.Context, req workspace.Request) answer.Answer {
		return eng.Service.Do(ctx, req, wop)
	}, check)
}

func textResult(text string, isErr bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
		IsError: isErr,
	}
}
