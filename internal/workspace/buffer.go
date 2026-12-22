package workspace

import (
	"context"
	"database/sql"
	"slices"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// pending is a v_log row waiting on this machine for a write to carry it.
type pending struct {
	entry   store.LogEntry
	humanID string // a human first seen on a read, to be recorded with the row
	added   time.Time
}

// buffer holds read rows per workspace. A row leaves only when a write that
// carried it was acknowledged, so a row is never lost to a refused upload;
// and rows have ids that the file ignores the second time, so carrying one
// twice is harmless.
type buffer struct {
	mu    sync.Mutex
	rows  map[string][]pending
	limit int
}

func newBuffer(limit int) *buffer { return &buffer{rows: map[string][]pending{}, limit: limit} }

func (b *buffer) add(ws string, p pending, now time.Time) {
	p.added = now
	b.mu.Lock()
	defer b.mu.Unlock()
	rows := append(b.rows[ws], p)
	if over := len(rows) - b.limit; over > 0 {
		// Writes to this workspace keep failing. Losing the oldest read
		// rows is better than this machine running out of memory.
		rows = slices.Delete(rows, 0, over)
		obs.Event(context.Background(), "read_log_rows_dropped", "workspace", ws, "rows", over)
	}
	b.rows[ws] = rows
}

func (b *buffer) snapshot(ws string) []pending {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.rows[ws])
}

func (b *buffer) ack(ws string, ids []string) {
	if len(ids) == 0 {
		return
	}
	done := make(map[string]bool, len(ids))
	for _, id := range ids {
		done[id] = true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	rows := slices.DeleteFunc(b.rows[ws], func(p pending) bool { return done[p.entry.ID] })
	if len(rows) == 0 {
		delete(b.rows, ws)
	} else {
		b.rows[ws] = rows
	}
}

// due returns the workspaces whose oldest row has waited at least after.
func (b *buffer) due(now time.Time, after time.Duration) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for ws, rows := range b.rows {
		if len(rows) > 0 && now.Sub(rows[0].added) >= after {
			out = append(out, ws)
		}
	}
	return out
}

func (b *buffer) workspaces() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, 0, len(b.rows))
	for ws := range b.rows {
		out = append(out, ws)
	}
	return out
}

func (s *Service) flushLoop() {
	defer close(s.stopped)
	t := time.NewTicker(s.cfg.FlushTick)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			for _, ws := range s.buf.due(s.cfg.Now(), s.cfg.FlushAfter) {
				ctx, cancel := context.WithTimeout(context.Background(), s.cfg.FlushAfter)
				s.flush(ctx, ws)
				cancel()
			}
		}
	}
}

// flush writes a workspace's buffered rows on their own.
func (s *Service) flush(ctx context.Context, ws string) {
	if len(s.buf.snapshot(ws)) == 0 {
		return
	}
	var carried []string
	err := s.mgr.Write(ctx, ws, func(ctx context.Context, conn *sql.Conn) error {
		ids, err := s.carry(ctx, conn, ws)
		if err != nil {
			return err
		}
		carried = ids
		_, err = store.FoldLog(ctx, conn, s.cfg.Now(), s.cfg.ReplayWindow)
		return err
	})
	if err != nil {
		if obs.CodeOf(err) != obs.Timeout {
			obs.Fail(ctx, "write buffered read rows", err)
		}
		return
	}
	s.buf.ack(ws, carried)
}
