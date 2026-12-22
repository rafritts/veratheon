// Package server is the MCP door: the endpoint bots call. It owns
// transport and identity and nothing else. For each tool call it resolves
// who is calling (VERATHEON_APP.md section 4, "Resolving who is calling"),
// finds the verb and op, refuses what it can refuse without opening a
// workspace, and hands the rest to workspace.Service.Do. Each verb is one
// tool whose schema and help are generated from its verb.Verb.
//
// Streamable HTTP in stateless mode: plain request and response, nothing
// remembered between calls, so the PAT is presented on every call.
package server

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rafritts/veratheon-tyrant/internal/calleraddr"
	"github.com/rafritts/veratheon-tyrant/internal/guide"
	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/ratelimit"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Doer runs a verb op against a workspace: workspace.Service.
// A refusal it answers with for a failure has been reported already, so the
// door ends the call with EndWith and writes no second error line.
type Doer interface {
	Do(ctx context.Context, req workspace.Request, op workspace.Op) answer.Answer
}

// Redeemer looks up and spends one-time codes in Supabase:
// supabase.Client. PeekCode learns the workspace without spending the code;
// ConsumeCode spends it once the workspace has accepted it, so a code the
// workspace refuses (at its cap on bots, say) can be used again.
type Redeemer interface {
	PeekCode(ctx context.Context, codeHash string) (string, error)
	ConsumeCode(ctx context.Context, codeHash string) error
}

// Config is what the door needs.
type Config struct {
	Verbs    []verb.Verb
	Service  Doer
	Signer   *identity.PATSigner
	Redeemer Redeemer
	Version  string
	// Draining reports that the machine is stopping: calls are answered
	// with a "retry shortly" refusal.
	Draining func() bool
	// AddrHeader names a header set by a trusted proxy that carries the
	// caller's address (Fly-Client-IP on Fly). Empty: the connection's.
	AddrHeader string
	// RedeemLimit and RedeemWindow cap code redemption attempts per
	// address. Zero: 6 a minute. A code is eight characters from thirty
	// and lasts five minutes, so a handful of tries a minute leaves
	// guessing hopeless while a bot that mistypes its code can still retry.
	RedeemLimit  int
	RedeemWindow time.Duration
	// BotCallLimit caps one PAT's calls a minute, WorkspaceCallLimit those
	// of all a workspace's PATs together, and FailedCredentialLimit an
	// address's calls with a missing or invalid PAT. Zero: the limits
	// package's numbers. Tests that make many fast calls with one PAT
	// raise them.
	BotCallLimit int
	// Demo reports whether a workspace is a demo, whose bot and workspace
	// caps are half the others'. Nil: none is.
	Demo                  func(workspaceID string) bool
	WorkspaceCallLimit    int
	FailedCredentialLimit int
	Now                   func() time.Time
	// Sleep is how a waiting call waits between its runs (verb.Waiter);
	// default verb.Sleep. Tests move a clock instead.
	Sleep func(ctx context.Context, d time.Duration) bool
}

// addrHeader carries the key of the caller's address from the HTTP layer to the tool
// handler, which sees only headers. It is always overwritten, so a caller
// cannot set it.
const addrHeader = "X-Veratheon-Caller-Addr"

// Server is the MCP door.
type Server struct {
	cfg     Config
	verbs   map[string]verb.Verb
	limiter *ratelimit.Limiter
	// botCalls, wsCalls and failed count calls per PAT, per workspace and
	// per address with a failed PAT (callcap.go).
	botCalls, wsCalls, failed *ratelimit.Limiter
	badPATMu                  sync.Mutex
	badPATs                   map[string]badPAT
	handler                   http.Handler
}

type badPAT struct {
	code  obs.Code
	until time.Time
}

// New builds the door. Serve it at POST /mcp.
func New(cfg Config) *Server {
	if cfg.RedeemLimit == 0 {
		cfg.RedeemLimit = limits.RedemptionsPerMinute
	}
	if cfg.RedeemWindow == 0 {
		cfg.RedeemWindow = time.Minute
	}
	cfg.BotCallLimit = orDefault(cfg.BotCallLimit, limits.BotCallsPerMinute)
	cfg.WorkspaceCallLimit = orDefault(cfg.WorkspaceCallLimit, limits.WorkspaceCallsPerMinute)
	cfg.FailedCredentialLimit = orDefault(cfg.FailedCredentialLimit, limits.FailedCredentialsPerMinute)
	if cfg.Draining == nil {
		cfg.Draining = func() bool { return false }
	}
	if cfg.Sleep == nil {
		cfg.Sleep = verb.Sleep
	}
	s := &Server{
		cfg:      cfg,
		verbs:    map[string]verb.Verb{},
		limiter:  ratelimit.New(cfg.RedeemLimit, cfg.RedeemWindow, cfg.Now),
		botCalls: ratelimit.New(cfg.BotCallLimit, time.Minute, cfg.Now),
		wsCalls:  ratelimit.New(cfg.WorkspaceCallLimit, time.Minute, cfg.Now),
		failed:   ratelimit.New(cfg.FailedCredentialLimit, time.Minute, cfg.Now),
		badPATs:  map[string]badPAT{},
	}
	ms := mcp.NewServer(&mcp.Implementation{Name: "veratheon", Title: "Veratheon", Version: cfg.Version},
		&mcp.ServerOptions{Instructions: guide.Instructions()})
	for _, v := range cfg.Verbs {
		s.verbs[v.Name] = v
		ms.AddTool(&mcp.Tool{Name: v.Name, Description: description(v), InputSchema: inputSchema(v)}, s.tool(v))
	}
	for _, d := range append(guide.All(), guide.Topics()...) {
		text := d.Text
		uri := "veratheon://guide/" + d.Name
		desc := "The " + d.Name + " guide. enter op=guide returns the one for your rank."
		if _, topic := guide.Topic(d.Name); topic {
			desc = "The guide's " + d.Name + " chapter, also enter op=guide topic=" + d.Name + "."
		}
		ms.AddResource(&mcp.Resource{URI: uri, Name: "guide-" + d.Name, MIMEType: "text/markdown",
			Description: desc},
			func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "text/markdown", Text: text}}}, nil
			})
	}
	// The SDK is given no logger: its lines could carry request content.
	s.handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return ms },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return s
}

// ServeHTTP records the key the caller's address is counted by where the
// tool handler can see it: the trusted proxy's header, else the
// connection's, an IPv6 address by its /64 (internal/calleraddr). The
// website never calls this door, so no call here can name a visitor.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.Header.Set(addrHeader, calleraddr.Source{ProxyHeader: s.cfg.AddrHeader}.Key(r))
	s.handler.ServeHTTP(w, r)
}

func (s *Server) now() time.Time {
	if s.cfg.Now != nil {
		return s.cfg.Now()
	}
	return time.Now()
}

func orDefault(n, def int) int {
	if n == 0 {
		return def
	}
	return n
}
