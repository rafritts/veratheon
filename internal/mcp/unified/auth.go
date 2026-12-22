// Package unified implements Veratheon's single unified MCP server covering
// both the terminal multiplexer (6 core verbs) and local Veratheon workspaces
// (dynamically exposed when a workspace is attached), served over Streamable
// HTTP (POST /mcp) and bridged over stdio (`veratheon mcp`).
package unified

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"os"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/localws"
	"github.com/rafritts/veratheon-tyrant/internal/mux/hostcfg"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

const agentCredFile = "agent.json"

// AgentCred is persisted in ~/.veratheon/agent.json (mode 0600) so `veratheon mcp`
// can authenticate to this host's local loopback MCP endpoint.
type AgentCred struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// WriteAgentFile creates a fresh random bearer token and writes agent.json.
func WriteAgentFile(configDir string, port int) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", obs.E(obs.Internal, "generate agent token", err)
	}
	tok := base64.RawURLEncoding.EncodeToString(b)
	if err := hostcfg.WriteJSON(configDir, agentCredFile, AgentCred{Port: port, Token: tok}); err != nil {
		return "", obs.E(obs.Internal, "write agent credential file", err)
	}
	return tok, nil
}

// ReadAgentFile reads agent.json from configDir.
func ReadAgentFile(configDir string) (AgentCred, error) {
	var c AgentCred
	if err := hostcfg.ReadJSON(configDir, agentCredFile, &c); err != nil {
		return AgentCred{}, obs.E(obs.NoCredential, "Veratheon is not running on this host (no agent.json). Start it with: veratheon start", err)
	}
	if c.Port <= 0 || c.Token == "" {
		return AgentCred{}, obs.E(obs.BadCredential, "agent.json is incomplete. Restart Veratheon with: veratheon restart", nil)
	}
	return c, nil
}

// Caller holds the resolved identity of an MCP request (both multiplexer session
// context and optional attached Veratheon workspace credential).
type Caller struct {
	Session       string
	Tmux          string
	Pane          string
	Client        string
	WorkspaceSlug string
	WorkspaceID   string
	PAT           *identity.PAT
	LocalOwner    bool
}

// HasWorkspace reports whether the caller is attached to a Veratheon workspace.
func (c Caller) HasWorkspace() bool {
	return c.WorkspaceID != "" || c.PAT != nil
}

// ResolveCaller validates bearer authentication and extracts session + workspace context.
func ResolveCaller(h http.Header, hostToken string, eng *localws.Engine) (Caller, error) {
	rawAuth := strings.TrimSpace(h.Get("Authorization"))
	bearer := ""
	if strings.HasPrefix(strings.ToLower(rawAuth), "bearer ") {
		bearer = strings.TrimSpace(rawAuth[7:])
	}

	c := Caller{
		Session:       strings.TrimSpace(h.Get("X-Veratheon-Session")),
		Tmux:          strings.TrimSpace(h.Get("X-Veratheon-Tmux")),
		Pane:          strings.TrimSpace(h.Get("X-Veratheon-Pane")),
		Client:        strings.TrimSpace(h.Get("X-Veratheon-Client")),
		WorkspaceSlug: strings.TrimSpace(h.Get("X-Veratheon-Workspace")),
	}

	hostOK := hostToken != "" && bearer != "" && subtle.ConstantTimeCompare([]byte(bearer), []byte(hostToken)) == 1
	if hostOK {
		c.LocalOwner = true
		// Optional explicit PAT override for workspace calls from a local session.
		if patRaw := strings.TrimSpace(h.Get("X-Veratheon-PAT")); patRaw != "" && eng != nil {
			if pat, err := eng.Signer.Parse(patRaw); err == nil {
				c.PAT = &pat
				c.WorkspaceID = pat.WorkspaceID
			}
		}
		if c.WorkspaceID == "" && c.WorkspaceSlug != "" && eng != nil {
			if meta, ok, err := eng.Lookup(c.WorkspaceSlug); err == nil && ok {
				c.WorkspaceID = meta.ID
				c.WorkspaceSlug = meta.Slug
			}
		}
		return c, nil
	}

	// Direct HTTP client authenticating with a Veratheon PAT.
	if bearer != "" && eng != nil {
		pat, err := eng.Signer.Parse(bearer)
		if err != nil {
			return Caller{}, obs.E(obs.BadCredential, "Invalid bearer token. Present a valid Veratheon PAT or local host token.", err)
		}
		c.PAT = &pat
		c.WorkspaceID = pat.WorkspaceID
		if list, err := eng.List(); err == nil {
			for _, m := range list {
				if m.ID == pat.WorkspaceID {
					c.WorkspaceSlug = m.Slug
					break
				}
			}
		}
		return c, nil
	}

	// Allow unauthenticated redeem calls (enter op=redeem) to reach the handler where code is checked.
	if bearer == "" {
		return Caller{}, obs.E(obs.NoCredential, "Missing Authorization: Bearer token.", nil)
	}
	return Caller{}, obs.E(obs.BadCredential, "Invalid host token.", nil)
}

// EnvSession returns VERATHEON_SESSION (falling back to TYRANT_SESSION).
func EnvSession() string {
	if v := os.Getenv("VERATHEON_SESSION"); v != "" {
		return v
	}
	return os.Getenv("TYRANT_SESSION")
}
