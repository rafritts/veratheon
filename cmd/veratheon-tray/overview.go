package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Session struct {
	ID        string
	Name      string
	Title     string
	Path      string
	Command   string
	Agent     string
	Waiting   bool
	Attention string
	Why       string
}

type Reach struct {
	Known     bool
	Reachable bool
	Maybe     bool
	Yet       bool
	Address   string
	Via       string
	Why       string
	Next      string
}

type Snapshot struct {
	Answered bool
	Old      bool
	HostName string
	Build    string
	Port     int
	Sessions []Session
	Reach    *Reach
	Updating bool
}

func str(m map[string]any, k string) string {
	if s, ok := m[k].(string); ok {
		return s
	}
	return ""
}

func obj(m map[string]any, k string) map[string]any {
	if o, ok := m[k].(map[string]any); ok {
		return o
	}
	return nil
}

func num(m map[string]any, k string) int {
	if f, ok := m[k].(float64); ok && f >= 0 && f < 1e9 {
		return int(f)
	}
	return 0
}

func parseOverview(body []byte) (Snapshot, bool) {
	snap := Snapshot{Answered: true}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil || m == nil {
		return snap, false
	}
	if _, ok := m["v"].(float64); !ok {
		return snap, false
	}
	list, ok := m["sessions"].([]any)
	if !ok {
		return snap, false
	}
	if h := obj(m, "host"); h != nil {
		snap.HostName = clean(str(h, "name"), 40)
	}
	if s := obj(m, "server"); s != nil {
		snap.Build = clean(str(s, "build"), 40)
		snap.Port = num(s, "port")
	}
	for _, it := range list {
		o, ok := it.(map[string]any)
		if !ok {
			continue
		}
		s := Session{
			ID:      clean(str(o, "id"), 40),
			Name:    clean(str(o, "name"), 80),
			Title:   clean(str(o, "title"), 120),
			Path:    clean(str(o, "path"), 400),
			Command: clean(str(o, "command"), 80),
		}
		if s.ID == "" {
			continue
		}
		if a := obj(o, "agent"); a != nil {
			s.Agent = clean(str(a, "label"), 40)
			if s.Agent == "" {
				s.Agent = clean(str(a, "id"), 40)
			}
		}
		if a := obj(o, "attention"); a != nil {
			s.Waiting = true
			s.Attention = clean(str(a, "kind"), 20)
			s.Why = clean(str(a, "text"), 120)
		}
		snap.Sessions = append(snap.Sessions, s)
	}
	if r := obj(m, "reach"); r != nil {
		rr := &Reach{Address: clean(str(r, "address"), 200)}
		if w := obj(r, "words"); w != nil {
			if b, ok := w["reachable"].(bool); ok {
				rr.Known, rr.Reachable = true, b
			}
			rr.Maybe, _ = w["maybe"].(bool)
			rr.Yet, _ = w["yet"].(bool)
			if a := clean(str(w, "address"), 200); a != "" {
				rr.Address = a
			}
			rr.Via = clean(str(w, "via"), 120)
			rr.Why = clean(str(w, "why"), 200)
			rr.Next = clean(str(w, "next"), 300)
		}
		snap.Reach = rr
	}
	if u := obj(m, "update"); u != nil {
		snap.Updating = str(u, "state") == "running"
	}
	return snap, true
}

func clean(s string, n int) string {
	var b strings.Builder
	count := 0
	space := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == '\u2028' || r == '\u2029' {
			r = ' '
		}
		if r == ' ' {
			if space || b.Len() == 0 {
				continue
			}
			space = true
		} else {
			space = false
		}
		if count >= n {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimRight(b.String(), " ")
}

type Client struct {
	Base string
	HTTP *http.Client
}

func newClient(base string) *Client {
	return &Client{Base: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 2500 * time.Millisecond}}
}

func (c *Client) get(path string) (int, []byte, error) {
	req, err := http.NewRequest("GET", c.Base+path, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	return res.StatusCode, body, err
}

func (c *Client) Read() Snapshot {
	code, body, err := c.get("/api/host/overview")
	if err != nil {
		return Snapshot{}
	}
	if code == 200 {
		if snap, ok := parseOverview(body); ok {
			return snap
		}
	}
	snap := Snapshot{Answered: true, Old: true}
	if code, body, err := c.get("/api/build"); err == nil && code == 200 {
		var b map[string]any
		if json.Unmarshal(body, &b) == nil {
			snap.Build = clean(fmt.Sprint(b["id"]), 40)
		}
	}
	return snap
}
