package peers

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const LinksMachines = "https://login.tailscale.com/admin/machines"

var (
	digitsPortRe = regexp.MustCompile(`^\d{1,5}$`)
	serveHostRe  = regexp.MustCompile(`(?i)^([a-z0-9.-]+\.[a-z0-9-]+)(?::(\d{1,5}))?$`)
)

// MachineTailscaleBin returns (bin, ask) matching the server's discovery mode.
func MachineTailscaleBin() (string, bool) {
	if v := os.Getenv("VERATHEON_TAILSCALE_BIN"); v != "" {
		return v, true
	}
	if _, ok := os.LookupEnv("VERATHEON_PEERS_FIXED"); ok {
		return "", false
	}
	return FindTailscale(), true
}

// TargetsPort reports whether a `tailscale serve` proxy target forwards to loopback:port.
func TargetsPort(target string, port int) bool {
	t := strings.TrimSpace(target)
	if t == "" {
		return false
	}
	if digitsPortRe.MatchString(t) {
		n, _ := strconv.Atoi(t)
		return n == port
	}
	raw := t
	if strings.Contains(raw, "://") {
		raw = strings.Replace(raw, "https+insecure:", "https:", 1)
	} else {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	switch host {
	case "127.0.0.1", "localhost", "::1", "0.0.0.0":
	default:
		return false
	}
	if u.Port() != "" {
		n, _ := strconv.Atoi(u.Port())
		return n == port
	}
	if u.Scheme == "https" {
		return port == 443
	}
	return port == 80
}

// ServedAt inspects parsed `tailscale serve status --json` for a proxy to port.
func ServedAt(config map[string]any, port int, dns string) (bool, string) {
	var found []string
	var walk func(v map[string]any, depth int)
	walk = func(v map[string]any, depth int) {
		if v == nil || depth > 6 {
			return
		}
		if webMap, ok := v["Web"].(map[string]any); ok {
			for hostPort, rawWeb := range webMap {
				web, _ := rawWeb.(map[string]any)
				handlers, _ := web["Handlers"].(map[string]any)
				matched := false
				for _, rawH := range handlers {
					if hm, ok := rawH.(map[string]any); ok {
						if proxy, ok := hm["Proxy"].(string); ok && TargetsPort(proxy, port) {
							matched = true
							break
						}
					}
				}
				if !matched {
					continue
				}
				if m := serveHostRe.FindStringSubmatch(hostPort); len(m) == 3 {
					addr := "https://" + strings.ToLower(m[1])
					if m[2] != "" && m[2] != "443" {
						addr += ":" + m[2]
					}
					found = append(found, addr)
				} else {
					found = append(found, "")
				}
			}
		}
		if tcpMap, ok := v["TCP"].(map[string]any); ok {
			for listen, rawTCP := range tcpMap {
				tcp, _ := rawTCP.(map[string]any)
				fwd, _ := tcp["TCPForward"].(string)
				if !TargetsPort(fwd, port) {
					continue
				}
				termTLS, _ := tcp["TerminateTLS"].(string)
				name := termTLS
				if name == "" {
					name = dns
				}
				if name != "" && digitsPortRe.MatchString(listen) {
					scheme := "http"
					if termTLS != "" {
						scheme = "https"
					}
					found = append(found, scheme+"://"+name+":"+listen)
				} else {
					found = append(found, "")
				}
			}
		}
		for k, child := range v {
			if k == "Web" || k == "TCP" {
				continue
			}
			if cm, ok := child.(map[string]any); ok {
				walk(cm, depth+1)
			}
		}
	}
	walk(config, 0)
	if len(found) == 0 {
		return false, ""
	}
	for _, a := range found {
		if a != "" {
			return true, a
		}
	}
	return true, ""
}

// ReachState describes how other devices can reach this host over Tailscale.
type ReachState struct {
	State   string `json:"state"`
	Address string `json:"address,omitempty"`
	Unknown bool   `json:"unknown,omitempty"`
	DNS     string `json:"dns,omitempty"`
}

// ReachWords holds human-readable components derived from a ReachState.
type ReachWords struct {
	Reachable *bool  `json:"reachable"`
	Address   string `json:"address,omitempty"`
	Via       string `json:"via,omitempty"`
	Why       string `json:"why,omitempty"`
	Next      string `json:"next,omitempty"`
	Maybe     bool   `json:"maybe,omitempty"`
}

// ServeCommand returns the tailscale serve command for port.
func ServeCommand(port int) string {
	return ServeCommandFor(port, port)
}

// ServeCommandFor returns the tailscale serve command publishing httpsPort -> 127.0.0.1:targetPort.
func ServeCommandFor(httpsPort, targetPort int) string {
	return fmt.Sprintf("tailscale serve --bg --https=%d http://127.0.0.1:%d", httpsPort, targetPort)
}

// DecideReach computes ReachState from system Tailscale status and serve snapshots.
func DecideReach(machineAsked bool, machineStatus *TailscaleStatusData, machineServe map[string]any, port int) ReachState {
	running := machineStatus != nil && machineStatus.BackendState == "Running"
	selfDNS := ""
	if machineStatus != nil && machineStatus.Self != nil {
		selfDNS = DNSName(machineStatus.Self.DNSName)
	}
	if running && machineServe != nil {
		if served, addr := ServedAt(machineServe, port, selfDNS); served {
			return ReachState{State: "serve", Address: addr}
		}
	}
	if running {
		return ReachState{State: "machine-tailscale-not-served", Unknown: machineServe == nil, DNS: selfDNS}
	}
	if !machineAsked {
		return ReachState{State: "unknown"}
	}
	return ReachState{State: "none"}
}

// Words formats ReachState into structured display strings.
func Words(r ReachState, port int) ReachWords {
	yes, no := true, false
	serveCmd := ServeCommand(port)
	switch r.State {
	case "serve":
		return ReachWords{Reachable: &yes, Address: r.Address, Via: "Tailscale Serve"}
	case "machine-tailscale-not-served":
		if r.Unknown {
			return ReachWords{
				Reachable: &no, Maybe: true,
				Why:  fmt.Sprintf("Tailscale runs here, but whether it serves port %d could not be read", port),
				Next: fmt.Sprintf("Check: tailscale serve status. If it is not served, run: %s", serveCmd),
			}
		}
		return ReachWords{
			Reachable: &no,
			Why:       fmt.Sprintf("Tailscale runs here but does not serve port %d", port),
			Next:      fmt.Sprintf("Run: %s", serveCmd),
		}
	case "none":
		return ReachWords{
			Reachable: &no,
			Why:       "Tailscale is not running on this machine",
			Next:      "Start Tailscale or run: tailscale up",
		}
	default:
		return ReachWords{Why: "Tailscale was not asked"}
	}
}

// AgentText formats reachability for the MCP status block.
func AgentText(r *ReachState, port int) string {
	if r == nil {
		return "not known yet"
	}
	w := Words(*r, port)
	if w.Reachable != nil && *w.Reachable {
		addr := w.Address
		if addr == "" {
			addr = "its tailscale serve address"
		}
		return fmt.Sprintf("other devices reach this host at %s (%s)", addr, w.Via)
	}
	if w.Reachable == nil {
		return "unknown (Tailscale was not asked)"
	}
	if w.Maybe {
		return fmt.Sprintf("other devices may not reach this host (%s). %s", w.Why, w.Next)
	}
	return fmt.Sprintf("other devices cannot reach this host (%s). %s", w.Why, w.Next)
}

// Public returns the public JSON representation of ReachState.
func Public(r ReachState) map[string]any {
	out := map[string]any{"state": r.State}
	if out["state"] == "" {
		out["state"] = "unknown"
	}
	if r.Address != "" {
		out["address"] = r.Address
	}
	if r.Unknown {
		out["unknown"] = true
	}
	return out
}
