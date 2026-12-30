package app

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon/internal/mux/peers"
	"github.com/rafritts/veratheon/internal/mux/push"
	"github.com/rafritts/veratheon/internal/mux/sessions"
)

func (s *Server) handlePush(w http.ResponseWriter, r *http.Request, parts []string, access string) {
	if len(parts) > 3 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
		return
	}
	op := ""
	if len(parts) == 3 {
		op = parts[2]
	}
	if op == "" && r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]any{"key": s.push.PublicKey(), "subscribers": s.push.Count()})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
		return
	}
	var body struct {
		Subscription push.Subscription `json:"subscription"`
		Endpoint     string            `json:"endpoint"`
		Target       string            `json:"target"`
		Title        string            `json:"title"`
		Body         string            `json:"body"`
		Key          string            `json:"key"`
		Renotify     bool              `json:"renotify"`
	}
	if err := readJSONBody(r, 16*1024, &body); err != nil {
		writeBodyErr(w, err, "")
		return
	}
	switch op {
	case "subscribe":
		res := s.push.Subscribe(body.Subscription)
		if res == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Not a push subscription this host can use"})
			return
		}
		if res == "new" {
			go s.announceTo(body.Subscription.Endpoint)
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "unsubscribe":
		writeJSON(w, http.StatusOK, map[string]bool{"ok": s.push.Unsubscribe(body.Endpoint)})
	case "forward":
		var target string
		switch access {
		case "peer":
			target = peers.CanonicalOrigin(r.Header.Get("Origin"))
		case "cloud":
			target = peers.CanonicalOrigin(body.Target)
			if target != "" && !s.peers.IsTrusted(target) {
				s.peers.RefreshOnDemand()
			}
			if target == "" || target == s.selfOrigin() || !s.peers.IsTrusted(target) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "Target is not a trusted peer"})
				return
			}
		default:
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a page served by a peer or Veratheon Cloud asks for this"})
			return
		}
		s.push.AddForward(target)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "peer":
		if access != "peer" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a peer sends this"})
			return
		}
		if !pushKeyRe.MatchString(body.Key) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Bad notification"})
			return
		}
		msg := push.Message{
			Title:    truncStr(body.Title, 120),
			Body:     truncStr(body.Body, 240),
			Tag:      "veratheon:" + body.Key,
			Key:      body.Key,
			URL:      "/?s=" + url.QueryEscape(body.Key),
			Renotify: body.Renotify,
		}
		go s.push.Send(context.Background(), msg, push.Topic(body.Key), "high", "")
		writeJSON(w, http.StatusOK, map[string]int{"subscribers": s.push.Count()})
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
	}
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request, parts []string) {
	ctx := r.Context()
	if len(parts) == 2 {
		if r.Method == http.MethodGet {
			s.presence.Note(r.URL.Query(), RequestMetaFrom(r))
			list, err := s.sessions.List(ctx, false)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"now":      list.Now,
				"sessions": list.Sessions,
				"build":    s.cfg.Build.ID,
			})
			return
		}
		if r.Method == http.MethodPost {
			var in sessions.CreateInput
			if err := readJSONBody(r, 64*1024, &in); err != nil {
				writeBodyErr(w, err, "")
				return
			}
			created, err := s.sessions.Create(ctx, in)
			if err != nil {
				writeSessionErr(w, err)
				return
			}
			writeJSON(w, http.StatusCreated, created)
			return
		}
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
		return
	}

	id := parts[2]
	if !sessions.IDRe.MatchString(id) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Bad session id"})
		return
	}
	if !s.sessions.Has(ctx, id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "That session no longer exists"})
		return
	}
	action := ""
	if len(parts) > 3 {
		action = parts[3]
	}
	switch {
	case action == "files":
		op := ""
		if len(parts) > 4 {
			op = parts[4]
		}
		setSecHeaders(w.Header(), nil)
		if err := s.files.Handle(w, r, id, op); err != nil {
			writeFilesErr(w, err)
		}
	case action == "images" && len(parts) == 4:
		setSecHeaders(w.Header(), nil)
		if err := s.images.Handle(w, r); err != nil {
			writeFilesErr(w, err)
		}
	case action == "" && len(parts) == 3 && r.Method == http.MethodDelete:
		if err := s.sessions.Kill(ctx, id); err != nil {
			writeSessionErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case action == "rename" && len(parts) == 4 && r.Method == http.MethodPost:
		var body struct {
			Name string `json:"name"`
		}
		if err := readJSONBody(r, 16*1024, &body); err != nil {
			writeBodyErr(w, err, "")
			return
		}
		if err := s.sessions.Rename(ctx, id, body.Name); err != nil {
			writeSessionErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case action == "text" && len(parts) == 4 && r.Method == http.MethodGet:
		txt, err := s.sessions.CaptureText(ctx, id)
		if err != nil {
			writeSessionErr(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		setSecHeaders(w.Header(), nil)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(txt))
	case action == "history" && len(parts) == 4 && r.Method == http.MethodGet:
		q := r.URL.Query()
		before, _ := strconv.Atoi(q.Get("before"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		page, err := s.sessions.CaptureHistory(ctx, id, before, limit)
		if err != nil {
			writeSessionErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
	case action == "select-window" && len(parts) == 4 && r.Method == http.MethodPost:
		var body struct {
			Index any `json:"index"`
		}
		if err := readJSONBody(r, 16*1024, &body); err != nil {
			writeBodyErr(w, err, "")
			return
		}
		idx := stringifyIndex(body.Index)
		if err := s.sessions.SelectWindow(ctx, id, idx); err != nil {
			writeSessionErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case action == "" || action == "rename" || action == "text" || action == "history" || action == "select-window":
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
	}
}

func (s *Server) handleRelay(w http.ResponseWriter, r *http.Request) {
	isWS := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
	write := isWS || (r.Method != http.MethodGet && r.Method != http.MethodHead)
	w.Header().Set("Vary", "Origin")

	if s.isCloudPreflight(r) {
		s.writeCloudPreflight(w, r)
		return
	}

	var access string
	if isWS {
		if ticket := strings.TrimSpace(r.URL.Query().Get("ticket")); ticket != "" {
			tAccess, ok := s.wsTickets.Consume(ticket, peers.CanonicalOrigin(r.Header.Get("Origin")))
			if !ok {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "Cross-origin request refused"})
				return
			}
			access = tAccess
		}
	}
	if access == "" {
		access = s.originAccess(r)
	}
	if access == "cloud" {
		w.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
	}
	if sfs := r.Header.Get("Sec-Fetch-Site"); (sfs == "cross-site" || sfs == "same-site") && access != "cloud" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Cross-origin request refused"})
		return
	}
	var origin string
	if access == "same" || access == "cloud" {
		origin = s.selfOrigin()
		if origin == "" && write {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "This host does not know its own tailnet address yet"})
			return
		}
	} else if access != "none" || write {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Cross-origin request refused"})
		return
	}

	kind := "http"
	if isWS {
		kind = "ws"
	}
	route := peers.ParseRelayPath(r.URL.RequestURI(), kind)
	if route == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such host"})
		return
	}
	target := s.peers.RelayTarget(route.ID)
	if target == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such host"})
		return
	}
	rest := route.Rest
	if access == "cloud" {
		rest = stripTokenQuery(rest)
	}
	if isWS {
		s.relays.Upgrade(w, r, *target, rest, origin)
		return
	}
	peers.RelayHTTP(w, r, *target, rest, origin)
}
