package record

import (
	"context"
	"errors"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
)

// An applier runs statements the service writes for the caller (an undo,
// a load, a recovery in place) exactly as a bot's own statements run: as
// the caller, under its guard, inside the record savepoint, with the
// pre-update hook recording what changed. So a generated change is
// allowed only where the caller's Grants allow it, lands in row history,
// is checked against table Rules and can itself be undone.
type applier struct {
	s       *session
	g       *guarded
	capt    *capture
	ex      *execution
	limited context.Context
	n       int
	start   time.Time
	done    []func()
}

// newApplier hardens the connection, installs the guard and the hook, and
// opens the record savepoint. close puts all of it back; the caller ends
// the savepoint with rollback or release first.
func (s *session) newApplier(ctx context.Context, limit time.Duration, capBytes int) (*applier, error) {
	conn := s.tx.Conn
	log := newChangeLog()
	a := &applier{s: s, ex: &execution{changes: log, reads: map[string]bool{}, writes: map[string]bool{}}, start: time.Now()}
	a.done = append(a.done, log.close)
	restore, err := sqlite.Harden(ctx, conn, limit == fileLimit)
	if err != nil {
		return nil, err
	}
	a.done = append(a.done, restore)
	g, unguard, err := guard(conn, s.access)
	if err != nil {
		a.close()
		return nil, err
	}
	a.g = g
	a.done = append(a.done, unguard)
	if a.capt, err = installCapture(conn, log); err != nil {
		a.close()
		return nil, err
	}
	a.capt.limit = capBytes
	a.done = append(a.done, func() { removeCapture(conn) })
	limited, cancel := context.WithTimeout(ctx, limit)
	a.limited = limited
	a.done = append(a.done, cancel)
	if _, err := conn.ExecContext(ctx, `SAVEPOINT record`); err != nil {
		a.close()
		return nil, obs.E(obs.Internal, "begin record savepoint", err)
	}
	return a, nil
}

func (a *applier) close() {
	for i := len(a.done) - 1; i >= 0; i-- {
		a.done[i]()
	}
	a.done = nil
}

// applied is what one generated statement did: how many rows it changed,
// and the first few of them.
type applied struct {
	n       int
	rows    []rowChange
	denial  *answer.Refusal
	err     error // SQLite would not run it: a constraint, say
	stopped bool
	overCap bool
}

// exec runs one statement with bound values and records what it changed.
// An error return is a defect; a statement SQLite refuses is in .err.
func (a *applier) exec(ctx context.Context, q string, args ...any) (applied, error) {
	var out applied
	m := a.ex.changes.mark()
	a.capt.start(a.n)
	r := a.g.exec(a.limited, q, args)
	a.capt.stop()
	a.n++
	switch {
	case r.denial != nil:
		ref, err := a.s.denied(ctx, statement{}, 0, 1, r.denial)
		out.denial = ref
		return out, err
	case r.stopped:
		out.stopped = true
		return out, nil
	case r.err != nil:
		out.err = r.err
		a.capt.drop(m)
		return out, nil
	}
	touched, complete, err := a.capt.take()
	if err != nil {
		return out, obs.E(obs.Internal, "read changed rows", err)
	}
	if !complete {
		out.overCap = true
		return out, nil
	}
	log := a.ex.changes
	if err := log.columns(ctx, a.s.tx.Conn, touched, a.n-1); err != nil {
		return out, err
	}
	out.n = log.Len() - m.n
	err = log.eachFrom(m, func(c rowChange) error {
		if len(out.rows) == maxReasons {
			return errStop
		}
		out.rows = append(out.rows, c)
		return nil
	})
	if err != nil {
		return out, err
	}
	for _, t := range r.eff.Reads() {
		a.ex.reads[t] = true
	}
	for _, t := range r.eff.Writes() {
		a.ex.writes[t] = true
	}
	return out, nil
}

// ddl runs a change of shape the service writes (an undo dropping a table
// the change created), reading the shape before and after as op=sql does.
func (a *applier) ddl(ctx context.Context, q string) (applied, error) {
	conn := a.s.tx.Conn
	before, err := readShapes(ctx, conn)
	if err != nil {
		return applied{}, err
	}
	a.capt.start(a.n)
	r := a.g.exec(a.limited, q, nil)
	a.capt.stop()
	a.n++
	var out applied
	switch {
	case r.denial != nil:
		ref, err := a.s.denied(ctx, statement{}, 0, 1, r.denial)
		out.denial = ref
		return out, err
	case r.err != nil:
		out.err = r.err
		return out, nil
	}
	after, err := readShapes(ctx, conn)
	if err != nil {
		return out, err
	}
	a.ex.changes.shapeChanged(a.n - 1)
	a.ex.shapes = append(a.ex.shapes, diffShapes(before, after, r.eff)...)
	for _, t := range r.eff.Writes() {
		a.ex.writes[t] = true
	}
	return out, nil
}

// exec runs a statement of ours with bound values under the guard.
func (g *guarded) exec(ctx context.Context, q string, args []any) result {
	var r result
	g.guard.Begin()
	rows, err := g.conn.QueryContext(ctx, q, args...)
	if err == nil {
		for rows.Next() {
		}
		err = rows.Err()
		if cerr := rows.Close(); err == nil {
			err = cerr
		}
	}
	r.eff, r.denial = g.guard.End()
	r.err = err
	if err != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil) {
		r.stopped = true
	}
	return r
}

// finish ends the savepoint: kept or rolled back.
func (a *applier) finish(ctx context.Context, keep bool) error {
	a.ex.took = time.Since(a.start)
	if !keep {
		return rollback(ctx, a.s.tx.Conn)
	}
	if _, err := a.s.tx.Conn.ExecContext(ctx, `RELEASE record`); err != nil {
		return obs.E(obs.Internal, "release record savepoint", err)
	}
	return nil
}
