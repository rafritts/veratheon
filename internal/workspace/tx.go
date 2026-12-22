package workspace

import (
	"context"
	"database/sql"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Op is the work of one verb op. Mutates decides the path.
//
// Run must be re-runnable: on the write path it can run more than once, on
// fresh copies of the file, before one run is uploaded (see
// checkout.WriteFunc). It must depend only on the Tx and the request, and
// must not change anything outside the Tx.
type Op struct {
	Mutates bool
	// Outside marks a read that hands out the means to change the
	// workspace later (an upload address; verb.Work.Outside). An archived
	// workspace refuses it as it refuses a change.
	Outside bool
	// WhileArchived lets the op change an archived workspace. Only what
	// must work while archived sets it: bringing the workspace back,
	// requesting or cancelling its deletion, recording a restore that
	// already happened, and feedback, which leaves the file as it was. Everything else that changes the file is refused
	// with obs.WorkspaceArchived (see archived.go). test/guard keeps the
	// list of who sets it.
	WhileArchived bool
	// WhileDeleting lets the op through while deletion has been requested,
	// when every other op is refused (plans.Book.Gate): reading the
	// workspace's settings, the briefing and the overview, and cancelling
	// the deletion. test/guard keeps the list of who sets it.
	WhileDeleting bool
	Run           func(ctx context.Context, tx *Tx) (answer.Answer, error)
	// After, when set, runs once Do has an answer for a call that was
	// accepted: not refused, not a dry run, and not replayed from the log,
	// so Run ran and its change (if any) is kept. It is cleanup outside the
	// workspace (verb.Work.After) and cannot change the answer.
	After func(ctx context.Context)
}

// Tx is what an op gets. On the write path Conn is inside a transaction on
// the working copy; on the read path it is read-only (ReadOnly is true).
type Tx struct {
	Conn        *sql.Conn
	Caller      Caller
	Now         time.Time
	WorkspaceID string
	RequestID   string // the caller's, "" if it sent none
	Why         string
	DryRun      bool // build the answer saying what would happen; the change is rolled back
	ReadOnly    bool
	Wait        Wait // how the call stands in a wait; zero when it does not wait

	ctx      context.Context // for Allow, whose signature has none
	allower  Allower
	admit    func(ctx context.Context, conn *sql.Conn, workspaceID string, kind store.Kind) error
	explain  func(error) error // see Config.Limit; nil when nothing is capped
	counts   obs.Counts
	override bool
	ranked   []string        // what rank allowed and no Grant would have: "write on area crm"
	rankedOp bool            // MarkOverride: the op itself is rank's
	sources  map[string]bool // the deciding source of each allowed Allow, for v_log.via
	missing  string          // what the last refused Allow lacked, for the refusal
	became   string
	// unchanged: the op succeeded and changed nothing (Unchanged).
	unchanged bool
	// quiet: a refusal of this op travels like an Unchanged write
	// (QuietRefusal).
	quiet bool
	seen  *sessions // see seen.go
	marks seenMarks
}

// Allow returns nil when the caller may act at level on target, and an
// *obs.Error with NoReadGrant, NoWriteGrant or NoManageGrant when it may
// not. An op that returns that error gets a refusal naming the missing
// Grant and who to ask for it.
func (tx *Tx) Allow(level grants.Level, target grants.Target) error {
	d, err := tx.Decide(level, target)
	if err != nil {
		return err
	}
	if d.Allowed {
		// The human's own calls are allowed by rank and are not
		// overrides: an override is a bot acting by rank. Veratheon's own
		// principals have the human's reach and are logged by their kind.
		owner := tx.Caller.Rank == store.RankHuman
		if d.Override && !owner {
			tx.override = true
			tx.rankedFor(level.String() + " on " + target.Askable())
		}
		if tx.sources == nil {
			tx.sources = map[string]bool{}
		}
		if owner {
			tx.sources[string(tx.Caller.Kind)] = true
		} else {
			tx.sources[d.Source()] = true
		}
		return nil
	}
	tx.missing = d.Missing
	return obs.E(refusalCode(level), "no Grant covers the target", nil)
}

// Decide is the decision Allow would act on, recording nothing: no override
// is logged and no refusal is set up. A verb uses it to offer only next
// calls the caller may make, and to say in a refusal what the caller does
// hold and through what.
func (tx *Tx) Decide(level grants.Level, target grants.Target) (grants.Decision, error) {
	return tx.allower.Can(tx.ctx, tx, level, target)
}

// May reports whether the caller could act at level on target, recording
// nothing. Next calls are offered only when it is true.
func (tx *Tx) May(level grants.Level, target grants.Target) bool {
	d, err := tx.Decide(level, target)
	return err == nil && d.Allowed
}

// Admit refuses a new principal of this kind when the workspace's plan has
// no room for it. Call it before inserting the principal.
func (tx *Tx) Admit(kind store.Kind) error {
	if tx.admit == nil || tx.ReadOnly {
		return nil
	}
	return tx.admit(tx.ctx, tx.Conn, tx.WorkspaceID, kind)
}

func refusalCode(l grants.Level) obs.Code {
	switch l {
	case grants.Read:
		return obs.NoReadGrant
	case grants.Write:
		return obs.NoWriteGrant
	}
	return obs.NoManageGrant
}

// MarkOverride logs the call as an override: allowed by rank alone where
// the design says so for a whole op rather than a Grant, as when the Chief
// of Staff uses the librarian's tools (ARCHITECTURE.md section 2, "What
// each level can do").
func (tx *Tx) MarkOverride() {
	if tx.Caller.Rank != store.RankHuman {
		tx.override, tx.rankedOp = true, true
	}
}

// Via records what allowed the call where no Grant decided it: standing
// the design gives outright, such as an issue's opener or assignee closing
// it ("opener", "assignee"), or a rank the design names for the op that is
// not an override ("librarian"). It goes to v_log.via with the deciding
// sources of every Allow.
func (tx *Tx) Via(source string) {
	if source == "" {
		return
	}
	if tx.sources == nil {
		tx.sources = map[string]bool{}
	}
	tx.sources[source] = true
}

// Unchanged says the op succeeded and changed nothing, as when an issue is
// closed that was already closed. The write is rolled back like a dry run:
// nothing is uploaded, and the log row waits with the read rows for the
// next write. No answer is kept for a replay, so the same call made again
// runs again and sees whatever has changed since.
func (tx *Tx) Unchanged() { tx.unchanged = true }

// QuietRefusal lets the refusal this op is about to return travel like an
// Unchanged write: nothing uploaded, the row buffered, no answer kept. It
// is for refusals a bot is expected to meet again and again while it
// polls, such as a take from a paused queue, which would otherwise upload
// the whole file once per poll. The op must have changed nothing.
func (tx *Tx) QuietRefusal() { tx.unchanged, tx.quiet = true, true }

func (tx *Tx) rankedFor(what string) {
	for _, w := range tx.ranked {
		if w == what {
			return
		}
	}
	tx.ranked = append(tx.ranked, what)
}

// overrideLine is the receipt's by rank: line for a change rank allowed
// where no Grant would have: the same calls watch counts as overrides.
func (tx *Tx) overrideLine() string {
	switch {
	case !tx.override:
		return ""
	case len(tx.ranked) == 0:
		return "this op is your rank's to use, not a Grant's; recorded as an override"
	}
	what := tx.ranked[0]
	if n := len(tx.ranked) - 1; n > 0 {
		what += " and " + strconv.Itoa(n) + " more"
	}
	return "no Grant of yours covers " + what + "; your rank allowed it, recorded as an override"
}

// via is what allowed the call, for v_log.via: its deciding sources,
// sorted and space-separated ("custody grant:12"), "" when it made no
// Grant decision.
func (tx *Tx) via() string {
	out := make([]string, 0, len(tx.sources))
	for s := range tx.sources {
		out = append(out, s)
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// Count records sizes for the log and the call line: rows changed, rows
// returned, bytes. Never values.
func (tx *Tx) Count(n obs.Counts) {
	tx.counts.RowsChanged += n.RowsChanged
	tx.counts.RowsReturned += n.RowsReturned
	tx.counts.Bytes += n.Bytes
}

// Became is called by an op run while redeeming a one-time code, once it
// has made the new principal, so that the call is attributed to it.
func (tx *Tx) Became(principalID string) { tx.became = principalID }
