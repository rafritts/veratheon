// Package unified implements Veratheon's terminal multiplexer MCP server
// covering the 7 core multiplexer verbs, served over Streamable HTTP
// (POST /mcp) and bridged over stdio (`veratheon mcp`).
package unified

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"os"
	"strings"

	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/obs"
)

const agentCredFile = "agent.json"

// AgentCred is persisted in ~/.veratheon/agent.json (mode 0600) so `veratheon mcp`
// can authenticate to this host's local loopback MCP endpoint.
type AgentCred struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// GenerateHostToken creates a fresh random bearer token for local MCP access.
func GenerateHostToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", obs.E(obs.Internal, "generate agent token", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// SaveAgentFile writes port and tok to agent.json in configDir.
func SaveAgentFile(configDir string, port int, tok string) error {
	if err := hostcfg.WriteJSON(configDir, agentCredFile, AgentCred{Port: port, Token: tok}); err != nil {
		return obs.E(obs.Internal, "write agent credential file", err)
	}
	return nil
}

// WriteAgentFile creates a fresh random bearer token and writes agent.json.
func WriteAgentFile(configDir string, port int) (string, error) {
	tok, err := GenerateHostToken()
	if err != nil {
		return "", err
	}
	if err := SaveAgentFile(configDir, port, tok); err != nil {
		return "", err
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

// Caller holds the resolved identity of an MCP request (multiplexer session).
type Caller struct {
	Session      string
	SessionToken string
	Tmux         string
	Pane         string
	Client       string
}

// ResolveCaller validates bearer authentication and extracts session context.
func ResolveCaller(h http.Header, hostToken string) (Caller, error) {
	rawAuth := strings.TrimSpace(h.Get("Authorization"))
	bearer := ""
	if strings.HasPrefix(strings.ToLower(rawAuth), "bearer ") {
		bearer = strings.TrimSpace(rawAuth[7:])
	}

	c := Caller{
		Session:      strings.TrimSpace(h.Get("X-Veratheon-Session")),
		SessionToken: strings.TrimSpace(h.Get("X-Veratheon-Session-Token")),
		Tmux:         strings.TrimSpace(h.Get("X-Veratheon-Tmux")),
		Pane:         strings.TrimSpace(h.Get("X-Veratheon-Pane")),
		Client:       strings.TrimSpace(h.Get("X-Veratheon-Client")),
	}

	hostOK := hostToken != "" && bearer != "" && subtle.ConstantTimeCompare([]byte(bearer), []byte(hostToken)) == 1
	if hostOK {
		return c, nil
	}
	if bearer == "" {
		return Caller{}, obs.E(obs.NoCredential, "Missing Authorization: Bearer token.", nil)
	}
	return Caller{}, obs.E(obs.BadCredential, "Invalid host token.", nil)
}

// EnvSession returns VERATHEON_SESSION.
func EnvSession() string {
	return os.Getenv("VERATHEON_SESSION")
}

// EnvSessionToken returns VERATHEON_SESSION_TOKEN.
func EnvSessionToken() string {
	return os.Getenv("VERATHEON_SESSION_TOKEN")
}
