package host

import (
	"os"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// pullWriter receives a download into a temporary file in the entry's
// directory, so installing it is a rename. The file is created on the first
// write, since a Get that answers "not modified" writes nothing. Bytes are
// counted against the budget as they arrive, which is how the budget is
// enforced before a pull would exceed it rather than after.
type pullWriter struct {
	c        *Cache
	dir      string
	f        *os.File
	path     string
	n        int64 // bytes written
	reserved int64 // part of n counted in c.inflight
}

func (w *pullWriter) Write(p []byte) (int, error) {
	if err := w.open(); err != nil {
		return 0, err
	}
	w.c.reserve(w, int64(len(p)))
	n, err := w.f.Write(p)
	w.n += int64(n)
	return n, err
}

func (w *pullWriter) open() error {
	if w.f != nil {
		return nil
	}
	if err := os.MkdirAll(w.dir, 0o755); err != nil {
		return obs.E(obs.Internal, "create workspace cache directory", err)
	}
	f, err := os.CreateTemp(w.dir, pullPrefix+"*")
	if err != nil {
		return obs.E(obs.Internal, "create pull file", err)
	}
	w.f, w.path = f, f.Name()
	return nil
}

// finish closes a complete download. An empty object still yields a file.
func (w *pullWriter) finish() error {
	if err := w.open(); err != nil {
		return err
	}
	err := w.f.Close()
	w.f = nil
	if err != nil {
		return obs.E(obs.Internal, "close pull file", err)
	}
	return nil
}

// discard gives back the budget still reserved and removes the temporary
// file unless it was installed (renamed away).
func (w *pullWriter) discard() {
	if w.f != nil {
		_ = w.f.Close()
	}
	if w.reserved != 0 {
		w.c.mu.Lock()
		w.c.inflight -= w.reserved
		w.c.mu.Unlock()
		w.reserved = 0
	}
	if w.path != "" {
		_ = removeIfPresent(w.path)
	}
}
