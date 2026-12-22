package agenthub

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mux/hostcfg"
)

const (
	replyTimeout  = 8 * time.Second
	holdDuration  = 2 * time.Minute
	askDuration   = 60 * time.Minute
	answerKeep    = 30 * time.Minute
	logMax        = 50
	callersMax    = 20
	callersWindow = 24 * time.Hour
	agentsFile    = "agents.json"
)

var devIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// ViewSender is the WebSocket write seam for pushing agent commands to a page.
type ViewSender interface {
	SendText(data []byte) error
}

// DeviceInfo identifies one connected browser device.
type DeviceInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// PanelState describes what side/sheet panel a device currently displays.
type PanelState struct {
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Line    int    `json:"line"`
	EndLine int    `json:"endLine"`
	Mode    string `json:"mode"`
	Dirty   bool   `json:"dirty"`
}

// ViewState holds a device's last reported terminal and UI state.
type ViewState struct {
	Cols        int         `json:"cols"`
	Rows        int         `json:"rows"`
	Theme       string      `json:"theme"`
	Mode        string      `json:"mode"`
	Autocorrect string      `json:"autocorrect"`
	ACSession   bool        `json:"acSession"`
	Visible     bool        `json:"visible"`
	Panel       *PanelState `json:"panel"`
	Unsent      bool        `json:"unsent"`
}

// View represents one connected browser page attached to a session.
type View struct {
	Key     any
	Sender  ViewSender
	SID     string
	Device  *DeviceInfo
	Name    string
	State   ViewState
	LastUse time.Time
	LastKey time.Time
	At      time.Time
	Order   int
}

// KeySpec is one custom shortcut button added to a session's phone key bar.
type KeySpec struct {
	Label string `json:"label"`
	Text  string `json:"text"`
	Key   string `json:"key,omitempty"`
}

// ActionLogEntry records one visible agent action (never typed text or content).
type ActionLogEntry struct {
	At      int64  `json:"at"`
	Agent   string `json:"agent"`
	Session string `json:"session"`
	Action  string `json:"action"`
}

// CallerSummary tracks a recently active MCP client.
type CallerSummary struct {
	Agent   string `json:"agent"`
	Session string `json:"session"`
	At      int64  `json:"at"`
	Calls   int    `json:"calls"`
}

// HeldCmd is a show command queued until a device opens the session.
type HeldCmd struct {
	Op    string
	Args  map[string]any
	By    map[string]any
	Until time.Time
}

type pendingReply struct {
	viewKey any
	ch      chan replyResult
}

type replyResult struct {
	ok     bool
	errMsg string
	result any
}

type agentsConfig struct {
	Enabled   *bool `json:"enabled,omitempty"`
	Terminals *bool `json:"terminals,omitempty"`
}

// Hub coordinates connected browser views, agent RPC commands, questions,
// session metadata, and the host's Grant switches.
type Hub struct {
	mu        sync.Mutex
	configDir string
	views     map[any]*View
	waiting   map[int]*pendingReply
	held      map[string][]HeldCmd
	asks      map[string]*Ask
	labels    map[string]string
	keys      map[string][]KeySpec
	lines     map[string]*LineState
	drafts    map[string]*draftGuard
	actions   []ActionLogEntry
	callers   map[string]*CallerSummary
	seq       int
	enabled   bool
	terminals bool
}

type draftGuard struct {
	since   *LineState
	dropped bool
}

// New creates a Hub loading persisted agent Grant switches from configDir.
func New(configDir string) *Hub {
	h := &Hub{
		configDir: configDir,
		views:     map[any]*View{},
		waiting:   map[int]*pendingReply{},
		held:      map[string][]HeldCmd{},
		asks:      map[string]*Ask{},
		labels:    map[string]string{},
		keys:      map[string][]KeySpec{},
		lines:     map[string]*LineState{},
		drafts:    map[string]*draftGuard{},
		callers:   map[string]*CallerSummary{},
		enabled:   true,
		terminals: false,
	}
	var cfg agentsConfig
	if err := hostcfg.ReadJSON(configDir, agentsFile, &cfg); err == nil {
		if cfg.Enabled != nil {
			h.enabled = *cfg.Enabled
		}
		if cfg.Terminals != nil {
			h.terminals = *cfg.Terminals
		}
	}
	return h
}

func (h *Hub) Enabled() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.enabled
}

func (h *Hub) Terminals() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.terminals
}

func (h *Hub) SetEnabled(on bool) {
	h.mu.Lock()
	was := h.enabled
	h.enabled = on
	term := h.terminals
	h.mu.Unlock()
	_ = hostcfg.WriteJSON(h.configDir, agentsFile, agentsConfig{Enabled: &on, Terminals: &term})
	if was == on {
		return
	}
	word := "off"
	if on {
		word = "on"
	}
	h.Note("Settings", "", "Agent control was switched "+word+" for this host")
	if !on {
		h.mu.Lock()
		for id, a := range h.asks {
			if a.Answer == nil {
				delete(h.asks, id)
				a.closeWaiters()
			}
		}
		h.labels = map[string]string{}
		h.held = map[string][]HeldCmd{}
		sids := make([]string, 0, len(h.keys))
		for sid := range h.keys {
			sids = append(sids, sid)
		}
		h.keys = map[string][]KeySpec{}
		h.mu.Unlock()
		for _, sid := range sids {
			h.Broadcast(sid, "keys", map[string]any{"keys": []KeySpec{}}, nil)
		}
		h.Broadcast("", "agents-off", map[string]any{}, nil)
	}
	h.Broadcast("", "note", map[string]any{}, map[string]any{"agent": "Settings", "what": "switched agent control " + word + " for this host"})
}

func (h *Hub) SetTerminals(on bool) {
	h.mu.Lock()
	was := h.terminals
	h.terminals = on
	en := h.enabled
	h.mu.Unlock()
	_ = hostcfg.WriteJSON(h.configDir, agentsFile, agentsConfig{Enabled: &en, Terminals: &on})
	if was == on {
		return
	}
	word := "off"
	if on {
		word = "on"
	}
	h.Note("Settings", "", "Agent typing in terminals was switched "+word+" for this host")
	h.Broadcast("", "note", map[string]any{}, map[string]any{"agent": "Settings", "what": "switched agent typing in terminals " + word + " for this host"})
}

// AddView registers a connected browser WebSocket on session sid.
func (h *Hub) AddView(key any, sender ViewSender, sid string) {
	h.mu.Lock()
	h.seq++
	h.views[key] = &View{Key: key, Sender: sender, SID: sid, At: time.Now(), Order: h.seq}
	h.mu.Unlock()
}

// RemoveView unregisters a closed browser WebSocket and fails any in-flight commands.
func (h *Hub) RemoveView(key any) {
	h.mu.Lock()
	delete(h.views, key)
	var failed []*pendingReply
	for n, pr := range h.waiting {
		if pr.viewKey == key {
			delete(h.waiting, n)
			failed = append(failed, pr)
		}
	}
	h.mu.Unlock()
	for _, pr := range failed {
		pr.ch <- replyResult{ok: false, errMsg: "The device closed the session before it answered."}
	}
}

// HandleMessage processes agent-* and claim JSON messages from a browser socket.
func (h *Hub) HandleMessage(key any, raw []byte) {
	var msg struct {
		T      string         `json:"t"`
		Soft   bool           `json:"soft"`
		Device map[string]any `json:"device"`
		State  map[string]any `json:"state"`
		N      int            `json:"n"`
		OK     bool           `json:"ok"`
		Error  string         `json:"error"`
		Result any            `json:"result"`
		ID     string         `json:"id"`
		Choice int            `json:"choice"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}
	switch msg.T {
	case "claim":
		if !msg.Soft {
			h.mu.Lock()
			if v := h.views[key]; v != nil {
				v.LastUse = time.Now()
			}
			h.mu.Unlock()
		}
	case "agent-state":
		h.onState(key, msg.Device, msg.State)
	case "agent-reply":
		h.onReply(key, msg.N, msg.OK, msg.Error, msg.Result)
	case "agent-answer":
		h.onAnswer(key, msg.ID, msg.Choice)
	}
}

func (h *Hub) onState(key any, dev, st map[string]any) {
	h.mu.Lock()
	v := h.views[key]
	if v == nil {
		h.mu.Unlock()
		return
	}
	first := v.Device == nil
	id, _ := dev["id"].(string)
	if !devIDRe.MatchString(id) {
		id = fmt.Sprintf("v%d", v.Order)
	}
	name, _ := dev["name"].(string)
	if cleaned, ok := CleanText(name, 32, false); ok {
		name = cleaned
	} else {
		name = "Device"
	}
	kind, _ := dev["kind"].(string)
	kind, _ = CleanText(kind, 32, false)
	v.Device = &DeviceInfo{ID: id, Name: name, Kind: kind}

	vs := ViewState{Theme: "dark", Mode: "raw", Autocorrect: "auto"}
	if st != nil {
		if c, ok := st["cols"].(float64); ok {
			vs.Cols = int(c)
		}
		if r, ok := st["rows"].(float64); ok {
			vs.Rows = int(r)
		}
		if th, ok := st["theme"].(string); ok {
			if c, ok := CleanText(th, 24, false); ok {
				vs.Theme = c
			}
		}
		if st["mode"] == "inline" {
			vs.Mode = "inline"
		}
		if ac, ok := st["autocorrect"].(string); ok && (ac == "auto" || ac == "on" || ac == "off") {
			vs.Autocorrect = ac
		}
		vs.ACSession, _ = st["acSession"].(bool)
		vs.Visible, _ = st["visible"].(bool)
		vs.Unsent, _ = st["unsent"].(bool)
		if p, ok := st["panel"].(map[string]any); ok {
			ps := &PanelState{Kind: "files"}
			if pk, ok := p["kind"].(string); ok {
				if c, ok := CleanText(pk, 16, false); ok {
					ps.Kind = c
				}
			}
			if pp, ok := p["path"].(string); ok {
				if len(pp) > 1000 {
					pp = pp[:1000]
				}
				ps.Path = pp
			}
			if ln, ok := p["line"].(float64); ok {
				ps.Line = int(ln)
			}
			if el, ok := p["endLine"].(float64); ok {
				ps.EndLine = int(el)
			}
			if pm, ok := p["mode"].(string); ok {
				ps.Mode, _ = CleanText(pm, 16, false)
			}
			ps.Dirty, _ = p["dirty"].(bool)
			vs.Panel = ps
		}
	}
	v.State = vs
	if !first {
		h.mu.Unlock()
		return
	}
	now := time.Now()
	var toSend []map[string]any
	for _, hc := range h.held[v.SID] {
		if hc.Until.After(now) {
			toSend = append(toSend, map[string]any{"t": "agent", "n": 0, "op": hc.Op, "args": hc.Args, "by": hc.By})
		}
	}
	delete(h.held, v.SID)
	for _, a := range h.asks {
		if a.SID == v.SID && a.Answer == nil {
			toSend = append(toSend, map[string]any{"t": "agent", "n": 0, "op": "ask", "args": a.args(), "by": a.By})
		}
	}
	if ks, ok := h.keys[v.SID]; ok && len(ks) > 0 {
		toSend = append(toSend, map[string]any{"t": "agent", "n": 0, "op": "keys", "args": map[string]any{"keys": ks}, "by": nil})
	}
	sender := v.Sender
	h.mu.Unlock()
	for _, m := range toSend {
		if b, err := json.Marshal(m); err == nil {
			_ = sender.SendText(b)
		}
	}
}
