// Package workspace is the one way a verb op runs against a workspace.
//
// Every call from every door passes through Service.Do, which resolves the
// caller (Tyrant or human), runs the op on the right path (a checkout for
// a change, a read-only connection for a read), writes the audit trail and
// answers request-id retries from it.
package workspace

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/checkout"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/obs"
)

// Request is one verb op as a door hands it over.
type Request struct {
	WorkspaceID string
	Credential  Credential
	Verb, Op    string
	RequestID   string
	DryRun      bool
	Why         string
	Target      string
	Wait        Wait
	Args        map[string]any

	digest string
}

// Wait is where a call that waits stands, for each run of it a door makes.
type Wait struct {
	For    time.Duration
	Waited time.Duration
	More   bool
	Check  bool
}

func quietRun(req Request, r result) bool {
	return req.Wait.More && r.answer.Again != nil && !r.answer.Refused()
}

// Config sets the Service's timings. Zero values take the defaults.
type Config struct {
	FlushAfter   time.Duration
	FlushTick    time.Duration
	ReplayWindow time.Duration
	BufferLimit  int
	Now          func() time.Time
	Limit        func(ctx context.Context, conn *sql.Conn, workspaceID string) (explain func(error) error, lift func(), err error)
}

func (c *Config) defaults() {
	if c.FlushAfter == 0 {
		c.FlushAfter = 60 * time.Second
	}
	if c.FlushTick == 0 {
		c.FlushTick = c.FlushAfter / 6
	}
	if c.ReplayWindow == 0 {
		c.ReplayWindow = 24 * time.Hour
	}
	if c.BufferLimit == 0 {
		c.BufferLimit = 10000
	}
	if c.Now == nil {
		c.Now = time.Now
	}
}

// Service runs verb ops for every workspace this machine is asked about.
type Service struct {
	cfg  Config
	mgr  *checkout.Manager
	buf  *buffer
	seen *sessions

	stop      chan struct{}
	stopped   chan struct{}
	closeOnce sync.Once
}

// New makes a Service over a checkout Manager whose Hooks.Schema is
// store.Schema. Close the Service before the Manager.
func New(cfg Config, mgr *checkout.Manager) *Service {
	cfg.defaults()
	s := &Service{
		cfg:     cfg,
		mgr:     mgr,
		buf:     newBuffer(cfg.BufferLimit),
		seen:    newSessions(seenLimit),
		stop:    make(chan struct{}),
		stopped: make(chan struct{}),
	}
	go s.flushLoop()
	return s
}

// Close stops the timed flush and writes what is buffered, until ctx ends.
func (s *Service) Close(ctx context.Context) {
	s.closeOnce.Do(func() {
		close(s.stop)
		<-s.stopped
		for _, ws := range s.buf.workspaces() {
			s.flush(ctx, ws)
		}
	})
}

type result struct {
	answer    answer.Answer
	caller    Caller
	counts    obs.Counts
	via       string
	unchanged bool
	marks     pendingMarks
}

// Do runs op for req and always answers: any failure is a refusal.
func (s *Service) Do(ctx context.Context, req Request, op Op) answer.Answer {
	start := time.Now()
	call := obs.CallFrom(ctx)
	if call != nil {
		call.Workspace, call.Verb, call.Op = req.WorkspaceID, req.Verb, req.Op
	}

	if req.RequestID != "" {
		req.digest = callDigest(req)
	}
	var r result
	switch {
	case req.Wait.Check && op.Mutates:
		r.answer = refusal(obs.E(obs.Internal, "a check between waiting runs asked for the write path", nil))
	case op.Mutates:
		r = s.write(ctx, req, op, start)
	default:
		r = s.read(ctx, req, op, start)
	}

	if call != nil {
		call.CallerKind = string(r.caller.Kind)
		if !req.Wait.Check {
			call.AddCounts(r.counts)
		}
	}
	if op.After != nil && !r.answer.Refused() && !req.DryRun && !r.answer.Replayed {
		op.After(ctx)
	}
	return r.answer
}

func refusal(err error) answer.Answer { return answer.Answer{Refusal: answer.Refuse(err)} }

func failure(ctx context.Context, req Request, err error) answer.Answer {
	if obs.CodeOf(err).Failure() {
		obs.Fail(ctx, req.Verb+" "+req.Op, err)
	}
	return refusal(err)
}

func (s *Service) newTx(conn *sql.Conn, req Request, c Caller, now time.Time, readOnly bool) *Tx {
	return &Tx{
		Conn: conn, Caller: c, Now: now, WorkspaceID: req.WorkspaceID, RequestID: req.RequestID,
		Why: req.Why, DryRun: req.DryRun, ReadOnly: readOnly, Wait: req.Wait, seen: s.seen,
	}
}
