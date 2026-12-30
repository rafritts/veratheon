package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/mux/push"
	"github.com/rafritts/veratheon/internal/mux/sessions"
)

func (s *Server) pushMessageFor(sess sessions.Session) push.Message {
	a := sess.Attention
	words := "Waiting for you"
	if a != nil {
		switch a.Kind {
		case "notify":
			if a.Text != "" {
				words = a.Text
			} else {
				words = "Sent a notification"
			}
		case "bell":
			words = "Rang the bell"
		default:
			if a.Agent != "" {
				words = a.Agent + " is waiting for you"
			}
		}
	}
	key := s.host.ID() + "/" + sess.ID
	title := sess.Name
	if sess.Title != nil && *sess.Title != "" {
		title = *sess.Title
	}
	body := words
	if len(s.peers.PageOrigins()) > 0 {
		body = words + " · " + s.host.Name()
	}
	return push.Message{
		Title: truncStr(title, 120),
		Body:  truncStr(body, 240),
		Tag:   "veratheon:" + key,
		Key:   key,
		URL:   "/?s=" + url.QueryEscape(key),
	}
}

type pushCoalescer struct {
	mu      sync.Mutex
	running bool
	pending bool
}

// Logf writes a diagnostic line to the server's log ring and callback.
func (s *Server) Logf(format string, args ...any) {
	if s.logf != nil {
		s.logf(format, args...)
	}
}

func (s *Server) scheduleAnnounceAttention() {
	s.pushQ.mu.Lock()
	s.pushQ.pending = true
	if s.pushQ.running {
		s.pushQ.mu.Unlock()
		return
	}
	s.pushQ.running = true
	s.pushQ.mu.Unlock()
	go func() {
		for {
			s.pushQ.mu.Lock()
			if !s.pushQ.pending {
				s.pushQ.running = false
				s.pushQ.mu.Unlock()
				return
			}
			s.pushQ.pending = false
			s.pushQ.mu.Unlock()
			s.announceAttention()
		}
	}()
}

func (s *Server) announceAttention() {
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	if s.push.Count() == 0 && len(s.push.Forwards()) == 0 && len(s.pushedSeq) == 0 {
		return
	}
	list, err := s.sessions.List(context.Background(), true)
	if err != nil {
		return
	}
	live := map[string]bool{}
	for _, sess := range list.Sessions {
		if sess.Attention == nil {
			continue
		}
		live[sess.ID] = true
		prev, existed := s.pushedSeq[sess.ID]
		if existed && prev == sess.Attention.Seq {
			continue
		}
		s.pushedSeq[sess.ID] = sess.Attention.Seq
		msg := s.pushMessageFor(sess)
		msg.Renotify = !existed
		go s.push.Send(context.Background(), msg, push.Topic(msg.Key), "high", "")
		go s.forwardPush(msg)
	}
	for sid := range s.pushedSeq {
		if !live[sid] {
			delete(s.pushedSeq, sid)
		}
	}
}

func (s *Server) announceTo(endpoint string) {
	list, err := s.sessions.List(context.Background(), true)
	if err != nil {
		return
	}
	for _, sess := range list.Sessions {
		if sess.Attention == nil {
			continue
		}
		msg := s.pushMessageFor(sess)
		msg.Renotify = true
		s.push.Send(context.Background(), msg, push.Topic(msg.Key), "high", endpoint)
	}
}

func (s *Server) forwardPush(msg push.Message) {
	from := s.selfOrigin()
	if from == "" {
		return
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	for _, origin := range s.push.Forwards() {
		if !s.peers.IsTrusted(origin) {
			continue
		}
		req, err := http.NewRequest(http.MethodPost, origin+"/api/push/peer", bytes.NewReader(body))
		if err != nil {
			continue
		}
		req.Header.Set("Origin", from)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		var reply struct {
			Subscribers int `json:"subscribers"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&reply)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound || (resp.StatusCode == http.StatusOK && reply.Subscribers == 0) {
			s.push.DropForward(origin)
		}
	}
}
