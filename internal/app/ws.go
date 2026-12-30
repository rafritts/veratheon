package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/rafritts/veratheon/internal/mux/control"
	"github.com/rafritts/veratheon/internal/mux/peers"
	"github.com/rafritts/veratheon/internal/mux/sessions"
)

const (
	wsMaxPayload   = 4 * 1024 * 1024
	wsMaxClients   = 64
	wsPingInterval = 25 * time.Second
	wsWriteTimeout = 10 * time.Second
)

type wsClient struct {
	conn *websocket.Conn
	wmu  sync.Mutex
	ctx  context.Context
}

func (c *wsClient) SendText(data []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	wctx, cancel := context.WithTimeout(c.ctx, wsWriteTimeout)
	defer cancel()
	return c.conn.Write(wctx, websocket.MessageText, data)
}

func (c *wsClient) SendBinary(data []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	wctx, cancel := context.WithTimeout(c.ctx, wsWriteTimeout)
	defer cancel()
	return c.conn.Write(wctx, websocket.MessageBinary, data)
}

func (c *wsClient) Close(code int, reason string) error {
	return c.conn.Close(websocket.StatusCode(code), reason)
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var access string
	if ticket := strings.TrimSpace(q.Get("ticket")); ticket != "" {
		tAccess, ok := s.wsTickets.Consume(ticket, peers.CanonicalOrigin(r.Header.Get("Origin")))
		if !ok {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		access = tAccess
	} else {
		access = s.originAccess(r)
	}
	if access != "same" && access != "peer" && access != "cloud" {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	sid := q.Get("s")
	if !sessions.IDRe.MatchString(sid) {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}

	s.wsMu.Lock()
	tooMany := len(s.wsClients)+s.wsPending >= wsMaxClients
	if !tooMany {
		s.wsPending++
	}
	s.wsMu.Unlock()
	if tooMany {
		http.Error(w, "Too many open terminal connections", http.StatusTooManyRequests)
		return
	}
	pending := true
	defer func() {
		if pending {
			s.wsMu.Lock()
			s.wsPending--
			s.wsMu.Unlock()
		}
	}()

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Origin already strictly validated above.
		CompressionMode:    websocket.CompressionContextTakeover,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(wsMaxPayload)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	client := &wsClient{conn: conn, ctx: ctx}
	meta := RequestMetaFrom(r)
	s.wsMu.Lock()
	s.wsPending--
	pending = false
	s.wsClients[client] = struct{}{}
	s.viewMeta[client] = meta
	s.wsMu.Unlock()

	s.attention.SetViewer(client, sid, false)
	s.hub.AddView(client, client, sid)
	defer func() {
		s.hub.RemoveView(client)
		s.attention.RemoveViewer(client)
		s.wsMu.Lock()
		delete(s.wsClients, client)
		delete(s.viewMeta, client)
		s.wsMu.Unlock()
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}()

	if !s.sessions.Has(ctx, sid) {
		_ = client.SendText([]byte(`{"t":"exit","reason":"missing"}`))
		_ = conn.Close(4004, "no such session")
		return
	}

	sizing := "follow"
	if q.Get("sizing") == "never" {
		sizing = "never"
	}
	claim := "soft"
	if q.Get("claim") == "hard" {
		claim = "hard"
	}

	att, err := control.Attach(ctx, client, control.AttachConfig{
		Tmux:       s.tmux,
		Sizes:      s.sizes,
		SID:        sid,
		Cols:       clampDim(q.Get("cols"), 80, 500),
		Rows:       clampDim(q.Get("rows"), 24, 300),
		Sizing:     sizing,
		Claim:      claim,
		HasSession: s.sessions.Has,
		OnInput: func(ev control.InputEvent) bool {
			if !ev.Agent {
				s.attention.NoteInput(sid)
			}
			return s.hub.NoteInput(sid, client, ev.Kind, ev.Text, ev.Enter, ev.Agent)
		},
		OnPID: func(pid int, added bool) {
			if pid <= 0 {
				return
			}
			s.wsMu.Lock()
			if added {
				s.ctrlPIDs[pid] = true
			} else {
				delete(s.ctrlPIDs, pid)
			}
			s.wsMu.Unlock()
		},
	})
	if err != nil {
		_ = client.SendText([]byte(`{"t":"exit","reason":"error"}`))
		return
	}
	defer att.End("")

	// Periodic ping so dead mobile sockets close promptly.
	go func() {
		tk := time.NewTicker(wsPingInterval)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				pctx, pcancel := context.WithTimeout(ctx, wsWriteTimeout)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		isBin := typ == websocket.MessageBinary
		if !isBin {
			s.noteViewerVisibility(client, sid, data)
			s.hub.HandleMessage(client, data)
		}
		att.HandleMessage(data, isBin)
	}
}

func (s *Server) noteViewerVisibility(client *wsClient, sid string, raw []byte) {
	var msg struct {
		T       string `json:"t"`
		Visible bool   `json:"visible"`
	}
	if json.Unmarshal(raw, &msg) == nil && msg.T == "view" {
		s.attention.SetViewer(client, sid, msg.Visible)
	}
}

func (s *Server) broadcastAttention() {
	msg := []byte(`{"t":"attention"}`)
	s.wsMu.Lock()
	clients := make([]*wsClient, 0, len(s.wsClients))
	for c := range s.wsClients {
		clients = append(clients, c)
	}
	s.wsMu.Unlock()
	for _, c := range clients {
		go func(cl *wsClient) { _ = cl.SendText(msg) }(c)
	}
}

func (s *Server) closeAllWS() {
	s.wsMu.Lock()
	clients := make([]*wsClient, 0, len(s.wsClients))
	for c := range s.wsClients {
		clients = append(clients, c)
	}
	s.wsMu.Unlock()
	for _, c := range clients {
		_ = c.Close(int(websocket.StatusGoingAway), "server shutting down")
	}
}
