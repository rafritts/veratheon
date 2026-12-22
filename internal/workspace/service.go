// Package workspace is the one way a verb op runs against a workspace.
//
// Every call from every door passes through Service.Do, which resolves the
// caller from the credential, runs the op on the right path (a checkout for
// a change, a read-only connection for a read), writes the audit trail and
// answers request-id retries from it. See VERATHEON_APP.md sections 4, 5
// ("What watch shows") and 7.
package workspace

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/checkout"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Request is one verb op as a door hands it over.
type Request struct {
	WorkspaceID string
	Credential  Credential
	Verb, Op    string
	RequestID   string // optional, from the caller; the replay key
	DryRun      bool
	Why         string
	Target      string // what the op is about, for the audit trail: a path or a table name, never content
	Wait        Wait   // set when a door runs this call again while it waits (verb.Work.Wait)
	// Args are the call's arguments as the door received them. Only their
	// digest is kept, with a stored answer, so a request id sent again
	// with another call is refused rather than replayed.
	Args map[string]any

	digest string // callDigest, set by Do when the call carries a request id
}

// Wait is where a call that waits stands, for each run of it a door makes.
type Wait struct {
	For    time.Duration // the whole wait asked for; 0 when the call does not wait
	Waited time.Duration // how long it has waited so far
	// More: the door will run the call again if this run answers Again.
	// Such a run that changes nothing writes no log row: the call's row
	// is its last run's, so a wait is one call in the audit trail.
	More bool
	// Check: this run is the read-only check a door makes between runs
	// (verb.Work.Ready), asking whether a run would find anything. It
	// writes nothing, refused or not, and adds nothing to the call: the
	// runs around it are the call.
	Check bool
}

// quietRun reports a run whose row is left to a later run of the same
// call: see Wait.More.
func quietRun(req Request, r result) bool {
	return req.Wait.More && r.answer.Again != nil && !r.answer.Refused()
}

// Config sets the Service's timings. Zero values take the defaults.
type Config struct {
	FlushAfter   time.Duration // a buffered read row is written within this; default 60s
	FlushTick    time.Duration // how often buffers are looked at; default FlushAfter/6
	ReplayWindow time.Duration // how long a request id is answered from the log; default 24h
	BufferLimit  int           // read rows held per workspace before the oldest are dropped; default 10000
	Now          func() time.Time
	// Allower decides Grants. Default: internal/grants.
	Allower Allower
	// Limit, when set, runs on the working copy before each op that
	// changes the workspace: plans.Book.Limit, which caps the file at the
	// plan's size. The op's error, and each batch step's, is passed through
	// explain, which turns a write refused at the cap into its refusal;
	// lift is called once the op is over, before the service's own rows.
	Limit func(ctx context.Context, conn *sql.Conn, workspaceID string) (explain func(error) error, lift func(), err error)
	// Admit, when set, refuses a new principal the plan has no room for:
	// plans.Book.CheckPrincipal. Ops reach it through Tx.Admit.
	Admit func(ctx context.Context, conn *sql.Conn, workspaceID string, kind store.Kind) error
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
	if c.Allower == nil {
		c.Allower = grantRules{}
	}
}

// Service runs verb ops for every workspace this machine is asked about.
type Service struct {
	cfg Config
	mgr *checkout.Manager
	buf *buffer
	// seen is what callers were shown in their sessions; see seen.go.
	seen *sessions

	stop      chan struct{}
	stopped   chan struct{}
	closeOnce sync.Once
}

// New makes a Service over a checkout Manager whose Hooks.Schema is
// store.Schema. Close the Service before the Manager: Close writes the
// buffered read rows through it.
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

// result is what one run of an op leaves for Do.
type result struct {
	answer   answer.Answer
	caller   Caller
	counts   obs.Counts
	override bool
	via      string // the call's deciding sources; see Tx.via
	// unchanged: a write that succeeded without changing anything; see
	// Tx.Unchanged.
	unchanged bool
	marks     pendingMarks // applied once a write's upload was accepted
}

// Do runs op for req and always answers: any failure is a refusal. A change
// is answered only after the upload that carries it was accepted. A refusal
// whose code is a failure has already been reported with obs.Fail; the door
// ends its call with obs.Call.EndWith.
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
	case req.Credential.Developer && op.Mutates:
		// The door refuses this already; the service holds the line too.
		r.answer = refusal(obs.E(obs.DeveloperReadOnly, "a developer credential asked for a change", nil))
	case req.Credential.Visitor && (op.Mutates || op.Outside):
		// The door lets a visitor reach reads only; the service holds the
		// line too.
		r.answer = refusal(obs.E(obs.NoCredential, "a visitor asked for a change", nil))
	case req.Credential.Support != "" && op.Mutates && strings.TrimSpace(req.Why) == "":
		r.answer = refusal(obs.E(obs.WhyRequired, "a support change carried no why", nil))
	case req.Credential.Redeeming && !op.Mutates:
		r.answer = refusal(obs.E(obs.NoCredential, "only a change can be made while redeeming a code", nil))
	case req.Wait.Check && op.Mutates:
		r.answer = refusal(obs.E(obs.Internal, "a check between waiting runs asked for the write path", nil))
	case op.Mutates:
		r = s.write(ctx, req, op, start)
	default:
		r = s.read(ctx, req, op, start)
	}

	if call != nil {
		call.CallerKind, call.Rank = string(r.caller.Kind), obsRank(r.caller.Rank)
		switch {
		case req.Credential.Developer:
			call.CallerKind, call.Rank = "developer", ""
		case req.Credential.Visitor:
			call.CallerKind, call.Rank = "visitor", ""
		case req.Credential.staffKind() != "":
			call.CallerKind, call.Rank = string(req.Credential.staffKind()), ""
		}
		if !req.Wait.Check {
			call.AddCounts(r.counts)
		}
	}
	if op.After != nil && !r.answer.Refused() && !req.DryRun && !r.answer.Replayed {
		op.After(ctx)
	}
	return r.answer
}

func obsRank(r store.Rank) string {
	if r == store.RankNone {
		return ""
	}
	return string(r)
}

func refusal(err error) answer.Answer { return answer.Answer{Refusal: answer.Refuse(err)} }

// failure is refusal for an error that is not a plain no: a failure (see
// obs.Code.Failure) is reported here, where its cause and stack are known,
// and the door ends the call without reporting it again.
func failure(ctx context.Context, req Request, err error) answer.Answer {
	if obs.CodeOf(err).Failure() {
		obs.Fail(ctx, req.Verb+" "+req.Op, err)
	}
	return refusal(err)
}

func (s *Service) newTx(ctx context.Context, conn *sql.Conn, req Request, c Caller, now time.Time, readOnly bool) *Tx {
	return &Tx{
		Conn: conn, Caller: c, Now: now, WorkspaceID: req.WorkspaceID, RequestID: req.RequestID,
		Why: req.Why, DryRun: req.DryRun, ReadOnly: readOnly, Wait: req.Wait, ctx: ctx, allower: s.cfg.Allower, admit: s.cfg.Admit, seen: s.seen,
	}
}
