package peers

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const LinksMachines = "https://login.tailscale.com/admin/machines"

var missingFix = map[string]string{
	"magicdns":           "Turn on MagicDNS: https://login.tailscale.com/admin/dns",
	"https-certificates": "Turn on HTTPS Certificates (under MagicDNS): https://login.tailscale.com/admin/dns",
	"device-approval":    "Approve this device: " + LinksMachines,
}

var (
	digitsPortRe = regexp.MustCompile(`^\d{1,5}$`)
	serveHostRe  = regexp.MustCompile(`(?i)^([a-z0-9.-]+\.[a-z0-9-]+)(?::(\d{1,5}))?$`)
)

// BuiltInStatus is the subset of the in-process tailnet status used for reachability.
type BuiltInStatus struct {
	BackendState string
	SignedIn     bool
	Serving      bool
	DNSName      string
	Origin       string
	Missing      []string
}

// HelperAddress returns the HTTPS origin of a built-in tailnet node.
func HelperAddress(st *BuiltInStatus) string {
	if st == nil {
		return ""
	}
	if st.Origin != "" {
		return st.Origin
	}
	if st.DNSName != "" {
		return "https://" + st.DNSName
	}
	return ""
}

// BuiltInConnected reports whether built-in Tailscale is actively serving.
func BuiltInConnected(st *BuiltInStatus) bool {
	return st != nil && st.SignedIn && st.Serving && len(st.Missing) == 0 && HelperAddress(st) != ""
}

// MachineTailscaleBin returns (bin, ask) matching the server's discovery mode.
func MachineTailscaleBin() (string, bool) {
	if v := os.Getenv("VERATHEON_TAILSCALE_BIN"); v != "" {
		return v, true
	}
	if v := os.Getenv("TYRANT_TAILSCALE_BIN"); v != "" {
		return v, true
	}
	if _, ok := os.LookupEnv("VERATHEON_PEERS_FIXED"); ok {
		return "", false
	}
	if _, ok := os.LookupEnv("TYRANT_PEERS_FIXED"); ok {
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

// ReachState describes how other devices can reach this host.
type ReachState struct {
	State   string   `json:"state"`
	Address string   `json:"address,omitempty"`
	Waiting string   `json:"waiting,omitempty"`
	Missing []string `json:"missing,omitempty"`
	Unknown bool     `json:"unknown,omitempty"`
	DNS     string   `json:"dns,omitempty"`
}

// ReachWords holds human-readable components derived from a ReachState.
type ReachWords struct {
	Reachable *bool  `json:"reachable"`
	Address   string `json:"address,omitempty"`
	Via       string `json:"via,omitempty"`
	Why       string `json:"why,omitempty"`
	Next      string `json:"next,omitempty"`
	Yet       bool   `json:"yet,omitempty"`
	Maybe     bool   `json:"maybe,omitempty"`
}

// ServeCommand returns the tailscale serve command for port.
func ServeCommand(port int) string {
	return fmt.Sprintf("tailscale serve --bg --https=%d http://127.0.0.1:%d", port, port)
}

// DecideReach computes ReachState from built-in and machine Tailscale snapshots.
func DecideReach(builtInOn bool, builtIn *BuiltInStatus, machineAsked bool, machineStatus *TailscaleStatusData, machineServe map[string]any, port int) ReachState {
	if builtInOn && BuiltInConnected(builtIn) {
		return ReachState{State: "built-in", Address: HelperAddress(builtIn)}
	}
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
	if builtInOn {
		w := builtInWaiting(builtIn)
		r := ReachState{State: "built-in-pending", Waiting: w}
		if w == "settings" && builtIn != nil {
			r.Missing = append([]string(nil), builtIn.Missing...)
		}
		return r
	}
	if running {
		return ReachState{State: "machine-tailscale-not-served", Unknown: machineServe == nil, DNS: selfDNS}
	}
	if !machineAsked {
		return ReachState{State: "unknown"}
	}
	return ReachState{State: "none"}
}

func builtInWaiting(st *BuiltInStatus) string {
	if st == nil {
		return "not-answering"
	}
	if st.BackendState == "NeedsMachineAuth" {
		return "approval"
	}
	for _, m := range st.Missing {
		if m == "device-approval" {
			return "approval"
		}
	}
	if len(st.Missing) > 0 {
		return "settings"
	}
	if !st.SignedIn {
		if st.BackendState == "NeedsLogin" {
			return "sign-in"
		}
		return "starting"
	}
	return "starting"
}

// Words formats ReachState into structured display strings.
func Words(r ReachState, port int) ReachWords {
	yes, no := true, false
	serveCmd := ServeCommand(port)
	switch r.State {
	case "built-in":
		return ReachWords{Reachable: &yes, Address: r.Address, Via: "built-in Tailscale"}
	case "serve":
		return ReachWords{Reachable: &yes, Address: r.Address, Via: "this machine's Tailscale, tailscale serve"}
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
			Next:      fmt.Sprintf("Run: %s  (or veratheon connect)", serveCmd),
		}
	case "built-in-pending":
		why, next := "built-in Tailscale is not serving yet", "See: veratheon status"
		switch r.Waiting {
		case "sign-in":
			why, next = "built-in Tailscale is waiting for the owner to sign in", "Run: veratheon connect"
		case "approval":
			why, next = "built-in Tailscale is waiting for an administrator to approve the device", "Approve it: "+LinksMachines
		case "settings":
			why = "built-in Tailscale needs tailnet settings turned on"
			var fixes []string
			for _, m := range r.Missing {
				if f, ok := missingFix[m]; ok {
					fixes = append(fixes, f)
				} else {
					fixes = append(fixes, "Missing: "+m)
				}
			}
			if len(fixes) > 0 {
				next = strings.Join(fixes, "; ")
			}
		case "starting":
			why, next = "built-in Tailscale is still opening its address", "Check again in a moment: veratheon status"
		case "not-answering":
			why, next = "built-in Tailscale is not answering", "See: veratheon logs"
		}
		return ReachWords{Reachable: &no, Yet: true, Why: why, Next: next}
	case "none":
		return ReachWords{Reachable: &no, Why: "no Tailscale here", Next: "Run: veratheon connect"}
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
	yet := ""
	if w.Yet {
		yet = " yet"
	}
	return fmt.Sprintf("other devices cannot reach this host%s (%s). %s", yet, w.Why, w.Next)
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
	if r.Waiting != "" {
		out["waiting"] = r.Waiting
	}
	if r.Unknown {
		out["unknown"] = true
	}
	return out
}

// ReachTracker caches reachability lookups for TTL.
type ReachTracker struct {
	mu        sync.Mutex
	portFn    func() int
	askStatus func() *TailscaleStatusData
	tsBin     string
	askMach   bool
	builtInFn func() (bool, *BuiltInStatus)
	ttl       time.Duration
	timeout   time.Duration

	last    *ReachState
	at      time.Time
	pending chan struct{}
}

// ReachTrackerConfig configures a ReachTracker.
type ReachTrackerConfig struct {
	Port      func() int
	AskStatus func() *TailscaleStatusData
	TSBin     string
	AskMach   bool
	BuiltIn   func() (bool, *BuiltInStatus)
	TTL       time.Duration
	Timeout   time.Duration
}

// NewReachTracker creates a cached reachability tracker.
func NewReachTracker(cfg ReachTrackerConfig) *ReachTracker {
	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = 15 * time.Second
	}
	to := cfg.Timeout
	if to <= 0 {
		to = 3 * time.Second
	}
	return &ReachTracker{
		portFn:    cfg.Port,
		askStatus: cfg.AskStatus,
		tsBin:     cfg.TSBin,
		askMach:   cfg.AskMach,
		builtInFn: cfg.BuiltIn,
		ttl:       ttl,
		timeout:   to,
	}
}

// Port returns the server's bound port.
func (t *ReachTracker) Port() int {
	if t.portFn != nil {
		return t.portFn()
	}
	return 8372
}

// Last returns the most recent cached ReachState without waiting.
func (t *ReachTracker) Last() *ReachState {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last == nil {
		return nil
	}
	cp := *t.last
	return &cp
}

// Get returns the current ReachState, refreshing if stale or fresh is true.
func (t *ReachTracker) Get(fresh bool) ReachState {
	t.mu.Lock()
	if !fresh && t.last != nil && time.Since(t.at) < t.ttl {
		r := *t.last
		t.mu.Unlock()
		return r
	}
	if t.pending != nil {
		ch := t.pending
		t.mu.Unlock()
		<-ch
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.last != nil {
			return *t.last
		}
		return ReachState{State: "unknown"}
	}
	ch := make(chan struct{})
	t.pending = ch
	t.mu.Unlock()

	var builtInOn bool
	var builtIn *BuiltInStatus
	if t.builtInFn != nil {
		builtInOn, builtIn = t.builtInFn()
	}
	var st *TailscaleStatusData
	var serve map[string]any
	if t.askMach {
		if t.askStatus != nil {
			st = t.askStatus()
		} else {
			st = TailscaleStatus(t.tsBin, t.timeout)
		}
		if st != nil && st.BackendState == "Running" && t.tsBin != "" {
			serve = TailscaleRawJSON(t.tsBin, []string{"serve", "status", "--json"}, t.timeout)
		}
	}
	res := DecideReach(builtInOn, builtIn, t.askMach, st, serve, t.Port())

	t.mu.Lock()
	t.last = &res
	t.at = time.Now()
	t.pending = nil
	t.mu.Unlock()
	close(ch)
	return res
}
