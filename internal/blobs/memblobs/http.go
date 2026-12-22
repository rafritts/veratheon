package memblobs

import (
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

// Handler serves the addresses the store signs: PUT /upload/<key> and GET
// /object/<key>, each with its token. Run it under the address given to
// SetBase. An upload to a key that exists is refused with 409, as Supabase
// refuses one.
func (s *Store) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /upload/", func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/upload/")
		g, ok := s.redeem(r.URL.Query().Get("token"), key, true)
		if !ok {
			http.Error(w, "bad or lapsed token", http.StatusForbidden)
			return
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read body", http.StatusBadRequest)
			return
		}
		if _, err := s.Head(r.Context(), key); err == nil {
			http.Error(w, "the resource already exists", http.StatusConflict)
			return
		}
		typ := r.Header.Get("Content-Type")
		if typ == "" {
			typ = g.typ
		}
		if err := s.store(key, data, int64(len(data)), typ); err != nil {
			http.Error(w, "too large", http.StatusRequestEntityTooLarge)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /object/", func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/object/")
		g, ok := s.redeem(r.URL.Query().Get("token"), key, false)
		if !ok {
			http.Error(w, "bad or lapsed token", http.StatusForbidden)
			return
		}
		s.mu.Lock()
		b, found := s.blobs[key]
		s.mu.Unlock()
		if !found {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", b.typ)
		w.Header().Set("Content-Length", strconv.Itoa(len(b.data)))
		if g.filename != "" {
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": g.filename}))
		}
		_, _ = w.Write(b.data)
	})
	return mux
}

func (s *Store) redeem(token, key string, put bool) (grant, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.signed[token]
	if !ok || g.key != key || g.put != put || s.now().After(g.expires) {
		return grant{}, false
	}
	return g, true
}
