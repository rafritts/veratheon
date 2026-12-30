package app

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/mux/peers"
)

const (
	wsTicketTTL = 30 * time.Second
	wsTicketMax = 256
)

type wsTicketEntry struct {
	access  string
	origin  string
	expires time.Time
}

type wsTicketStore struct {
	mu    sync.Mutex
	items map[string]wsTicketEntry
}

func newWSTicketStore() *wsTicketStore {
	return &wsTicketStore{items: map[string]wsTicketEntry{}}
}

func (st *wsTicketStore) Issue(access, origin string) string {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return ""
	}
	tok := base64.RawURLEncoding.EncodeToString(buf[:])
	now := time.Now()

	st.mu.Lock()
	defer st.mu.Unlock()
	for k, v := range st.items {
		if !now.Before(v.expires) {
			delete(st.items, k)
		}
	}
	for len(st.items) >= wsTicketMax {
		var oldestKey string
		var oldestExp time.Time
		for k, v := range st.items {
			if oldestKey == "" || v.expires.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expires
			}
		}
		if oldestKey == "" {
			break
		}
		delete(st.items, oldestKey)
	}
	st.items[tok] = wsTicketEntry{
		access:  access,
		origin:  origin,
		expires: now.Add(wsTicketTTL),
	}
	return tok
}

func (st *wsTicketStore) Consume(tok, origin string) (string, bool) {
	if tok == "" {
		return "", false
	}
	now := time.Now()
	st.mu.Lock()
	entry, ok := st.items[tok]
	if ok {
		delete(st.items, tok)
	}
	st.mu.Unlock()
	if !ok || !now.Before(entry.expires) || entry.origin != origin {
		return "", false
	}
	return entry.access, true
}

func (s *Server) handleWSTicket(w http.ResponseWriter, r *http.Request, access string) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
		return
	}
	if access != "same" && access != "peer" && access != "cloud" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Cross-origin request refused"})
		return
	}
	origin := peers.CanonicalOrigin(r.Header.Get("Origin"))
	tok := s.wsTickets.Issue(access, origin)
	if tok == "" {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Could not issue WebSocket ticket"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket":    tok,
		"expiresIn": int(wsTicketTTL / time.Second),
	})
}
