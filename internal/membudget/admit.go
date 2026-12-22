package membudget

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

// What a request takes from the machine's budget while it is served. A
// request's body is read whole and decoded: measured, the MCP door holds
// about four copies of a 3.9 MB body at once, so five are counted. The rest of a call, outside a SQL turn, holds little: its
// answer is bounded in size. A body of unknown length is counted at the
// most a door reads.
const (
	requestBase = 256 << 10
	bodyCopies  = 5
	requestWait = 5 * time.Second
)

// Admit serves a request only once its memory is reserved, and refuses
// one that cannot be reserved within a few seconds with HTTP 429 and the
// code rate_limited. maxBody is the longest body the door reads; a longer
// declared body is refused at once with 413 and too_large, and a body is
// never read past it.
func Admit(h http.Handler, maxBody int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size := r.ContentLength
		if size > maxBody {
			refuse(w, http.StatusRequestEntityTooLarge, "too_large", "The request is too large.")
			return
		}
		if size < 0 {
			size = maxBody
		}
		give, err := Machine.Take(r.Context(), requestBase+bodyCopies*size, requestWait, "request")
		if err != nil {
			w.Header().Set("Retry-After", strconv.Itoa(int(requestWait/time.Second)))
			refuse(w, http.StatusTooManyRequests, "rate_limited", busy{}.Say())
			return
		}
		defer give()
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		}
		h.ServeHTTP(w, r)
	})
}

func refuse(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": msg})
}
