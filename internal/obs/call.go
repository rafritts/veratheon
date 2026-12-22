package obs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"sync"
	"time"
)

// Call is the record of one request, from any door (MCP, the human API, a
// scheduled job). Code fills it in as the call proceeds; End writes it as a
// single "call" line. Its fields are the ones an operational event carries,
// and like an event it has no free-text field for content.
type Call struct {
	RequestID  string
	Workspace  string // opaque workspace id
	Door       string // "mcp", "api", "job"
	CallerKind string // "bot", "guest", "human", "developer", "support", "service"
	Rank       string // "chief_of_staff", "librarian", "" for none
	Verb       string
	Op         string

	start time.Time

	mu          sync.Mutex
	storage     Storage
	counts      Counts
	shape       string // a SQL statement's shape: see SetShape
	answerBytes int64
	extra       []slog.Attr
}

// Storage is the time a call spent on the checkout.
type Storage struct {
	LockWait     time.Duration
	Pull         time.Duration
	Apply        time.Duration
	Push         time.Duration
	PushRefusals int
	LockSkipped  bool // Supabase was unreachable and the call went on without it
}

// Counts are sizes, never values.
type Counts struct {
	RowsReturned int64
	RowsChanged  int64
	Bytes        int64
}

type callKey struct{}

// Begin starts a call and puts it in the context. An empty requestID gets a
// fresh one.
func Begin(ctx context.Context, door, requestID string) (context.Context, *Call) {
	if requestID == "" {
		requestID = NewRequestID()
	}
	c := &Call{RequestID: requestID, Door: door, start: time.Now()}
	return context.WithValue(ctx, callKey{}, c), c
}

// CallFrom returns the call in ctx, or nil.
func CallFrom(ctx context.Context) *Call {
	c, _ := ctx.Value(callKey{}).(*Call)
	return c
}

// NewRequestID makes an id for a call that arrived without one.
func NewRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "req_" + hex.EncodeToString(b)
}

// AddStorage folds one checkout's timings into the call. Safe on a nil call,
// so storage code need not care whether it runs inside one.
func (c *Call) AddStorage(s Storage) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.storage.LockWait += s.LockWait
	c.storage.Pull += s.Pull
	c.storage.Apply += s.Apply
	c.storage.Push += s.Push
	c.storage.PushRefusals += s.PushRefusals
	c.storage.LockSkipped = c.storage.LockSkipped || s.LockSkipped
}

// AddCounts folds sizes into the call. Safe on a nil call.
func (c *Call) AddCounts(n Counts) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts.RowsReturned += n.RowsReturned
	c.counts.RowsChanged += n.RowsChanged
	c.counts.Bytes += n.Bytes
}

// Set attaches a content-free attribute to the call line. For content, wrap
// the value with Content so it is dropped outside Dev.
func (c *Call) Set(attrs ...slog.Attr) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.extra = append(c.extra, attrs...)
}

// SetLimited records on the call line that the call was refused over a
// cap on calls: which cap ("bot", "workspace", "human", "address",
// "visitor"), its number, the seconds until it lets calls through, and who
// was held back under whoKey ("credential", a PAT's hash prefix; "user", a
// human's id), never content. who may be empty. Safe on a nil call.
func (c *Call) SetLimited(which string, limit, retryAfterSeconds int, whoKey, who string) {
	attrs := []slog.Attr{slog.String("limited", which), slog.Int("cap", limit), slog.Int("retry_after_s", retryAfterSeconds)}
	if who != "" {
		attrs = append(attrs, slog.String(whoKey, who))
	}
	c.Set(attrs...)
}

// SetShape records the shape of the SQL the call ran: keywords only, with
// every identifier and literal replaced (record.StatementShape). It must
// never be given the statement itself. Safe on a nil call.
func (c *Call) SetShape(shape string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.shape = shape
}

// SetAnswerBytes records the size of the text the caller was answered with,
// for the self-measurement of calls and answer sizes per kind of task.
// Safe on a nil call.
func (c *Call) SetAnswerBytes(n int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answerBytes = int64(n)
}

// Snapshot returns what the call has recorded so far. The audit trail and
// operational events are built from it.
func (c *Call) Snapshot() (Storage, Counts, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.storage, c.counts, time.Since(c.start)
}

// End writes the call line, and an error line if the call failed with a
// defect or a storage failure. A refusal (a missing Grant, a broken Rule) is
// an expected outcome and gets no error line.
func (c *Call) End(ctx context.Context, err error) {
	if c == nil {
		return
	}
	code := CodeOf(err)
	c.line(ctx, code)
	if err != nil && code.Failure() {
		logger.Load().LogAttrs(ctx, slog.LevelError, "error",
			slog.String("request_id", c.RequestID),
			slog.String("workspace", c.Workspace),
			slog.String("what", c.Verb+" "+c.Op),
			slog.String("code", string(code)),
			slog.String("err", err.Error()),
			slog.String("stack", StackOf(err)),
		)
	}
}

// EndWith writes the call line with code and no error line. It is for a
// failure that was already reported with Fail where its cause and stack
// were known, so the door does not report it a second time.
func (c *Call) EndWith(ctx context.Context, code Code) {
	if c == nil {
		return
	}
	c.line(ctx, code)
}

func (c *Call) line(ctx context.Context, code Code) {
	st, n, took := c.Snapshot()
	attrs := []slog.Attr{
		slog.String("request_id", c.RequestID),
		slog.String("workspace", c.Workspace),
		slog.String("door", c.Door),
		slog.String("caller_kind", c.CallerKind),
		slog.String("rank", c.Rank),
		slog.String("verb", c.Verb),
		slog.String("op", c.Op),
		slog.String("outcome", Outcome(code)),
		slog.String("code", string(code)),
		slog.Int64("duration_ms", took.Milliseconds()),
		slog.Int64("lock_wait_ms", st.LockWait.Milliseconds()),
		slog.Int64("pull_ms", st.Pull.Milliseconds()),
		slog.Int64("apply_ms", st.Apply.Milliseconds()),
		slog.Int64("push_ms", st.Push.Milliseconds()),
		slog.Int("push_refusals", st.PushRefusals),
		slog.Bool("lock_skipped", st.LockSkipped),
		slog.Int64("rows_returned", n.RowsReturned),
		slog.Int64("rows_changed", n.RowsChanged),
		slog.Int64("bytes", n.Bytes),
	}
	c.mu.Lock()
	shape, answerBytes := c.shape, c.answerBytes
	attrs = append(attrs, c.extra...)
	c.mu.Unlock()
	if shape != "" {
		attrs = append(attrs, slog.String("statement_shape", shape))
	}
	if answerBytes > 0 {
		attrs = append(attrs, slog.Int64("answer_bytes", answerBytes))
	}
	publishCall(Ended{At: time.Now(), Door: c.Door, Workspace: c.Workspace, CallerKind: c.CallerKind, Rank: c.Rank,
		Verb: c.Verb, Op: c.Op, Code: code, Duration: took, Storage: st, Counts: n, Shape: shape, AnswerBytes: answerBytes})

	level := slog.LevelInfo
	if code == Internal {
		level = slog.LevelError
	}
	logger.Load().LogAttrs(ctx, level, "call", attrs...)
}

// Outcome is the coarse result: "ok", "refused" (the caller may not, or the
// data must not), "retry" (try again unchanged), "invalid" (the call itself
// was wrong) or "failed" (Veratheon's fault).
func Outcome(code Code) string {
	switch {
	case code == OK:
		return "ok"
	case code.Retryable():
		return "retry"
	case code.Failure():
		return "failed"
	}
	switch code {
	case NoReadGrant, NoWriteGrant, NoManageGrant, RankRequired, RuleBroken,
		NoCredential, BadCredential, CodeExpired, CodeUsed, Evicted, DeveloperReadOnly, WhyRequired, NotForSupport, SupportUnavailable,
		PaymentOverdue, WorkspaceCancelled, WorkspaceDeleting, WorkspaceArchived, SizeCap, PlanCap, HumansCap,
		DemoEnded, DemoLive, DemoDailyLimit:
		return "refused"
	}
	return "invalid"
}
