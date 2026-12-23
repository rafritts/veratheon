package app

import (
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mux/agenthub"
)

const (
	presenceTTL    = 40 * time.Second
	presenceVisTTL = 8 * time.Second
	presenceMax    = 100
)

var presenceIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// LogEntry is one timestamped server log line shown on /server.
type LogEntry struct {
	At    int64  `json:"at"`
	Level string `json:"level"`
	Text  string `json:"text"`
}

// LogRing keeps the most recent structured server log entries for the server overview page.
type LogRing struct {
	mu    sync.Mutex
	max   int
	lines []LogEntry
}

func NewLogRing(max int) *LogRing { return &LogRing{max: max} }

func (l *LogRing) Add(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	low := strings.ToLower(line)
	level := "info"
	switch {
	case strings.Contains(low, "error") || strings.Contains(low, "failed"):
		level = "error"
	case strings.Contains(low, "warn") || strings.Contains(low, "did not") || strings.Contains(low, "refused"):
		level = "warn"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, LogEntry{
		At:    time.Now().UnixMilli(),
		Level: level,
		Text:  line,
	})
	if len(l.lines) > l.max {
		l.lines = l.lines[len(l.lines)-l.max:]
	}
}

func (l *LogRing) Lines() []LogEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.lines) == 0 {
		return []LogEntry{}
	}
	return append([]LogEntry{}, l.lines...)
}

// RequestMeta describes where an HTTP or WebSocket request arrived from.
type RequestMeta struct {
	Addr   string
	Local  bool
	Origin string
}

// RequestMetaFrom extracts client tailnet IP (via X-Forwarded-For on loopback) and Origin host.
func RequestMetaFrom(r *http.Request) RequestMeta {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	isLoop := ip != nil && ip.IsLoopback()
	addr := ""
	if isLoop {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			last := strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
			if net.ParseIP(last) != nil {
				addr = last
			}
		}
	} else if ip != nil {
		addr = strings.ToLower(ip.String())
	}
	origin := ""
	if raw := r.Header.Get("Origin"); raw != "" {
		if u, err := url.Parse(raw); err == nil {
			origin = strings.ToLower(u.Host)
		}
	}
	return RequestMeta{Addr: addr, Local: addr == "" && isLoop, Origin: origin}
}

type presenceEntry struct {
	ID      string
	Name    string
	Kind    string
	Visible bool
	At      time.Time
	Meta    RequestMeta
}

// Presence tracks browser pages polling /api/sessions without an active session open.
type Presence struct {
	mu   sync.Mutex
	seen map[string]*presenceEntry
}

func NewPresence() *Presence { return &Presence{seen: map[string]*presenceEntry{}} }

func (p *Presence) pruneLocked(now time.Time) {
	for id, e := range p.seen {
		ttl := presenceTTL
		if e.Visible {
			ttl = presenceVisTTL
		}
		if now.Sub(e.At) > ttl {
			delete(p.seen, id)
		}
	}
}

func (p *Presence) Note(q url.Values, meta RequestMeta) {
	id := q.Get("device")
	if !presenceIDRe.MatchString(id) {
		return
	}
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.seen[id]; !ok && len(p.seen) >= presenceMax {
		p.pruneLocked(now)
		if len(p.seen) >= presenceMax {
			return
		}
	}
	name, _ := agenthub.CleanText(q.Get("name"), 32, false)
	if name == "" {
		name = "Device"
	}
	kind, _ := agenthub.CleanText(q.Get("kind"), 32, false)
	p.seen[id] = &presenceEntry{
		ID:      id,
		Name:    name,
		Kind:    kind,
		Visible: q.Get("visible") != "0",
		At:      now,
		Meta:    meta,
	}
}

func (p *Presence) List() []presenceEntry {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneLocked(now)
	out := make([]presenceEntry, 0, len(p.seen))
	for _, e := range p.seen {
		out = append(out, *e)
	}
	return out
}
