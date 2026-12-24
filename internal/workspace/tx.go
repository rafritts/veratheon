package workspace

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/obs"
)

// Op is the work of one verb op. Mutates decides the path.
//
// Run must be re-runnable: on the write path it can run more than once, on
// fresh copies of the file, before one run is uploaded. It must depend only
// on the Tx and the request, and must not change anything outside the Tx.
type Op struct {
	Mutates bool
	// Outside marks a read that hands out the means to change the
	// workspace later (an upload address; verb.Work.Outside). An archived
	// workspace refuses it as it refuses a change.
	Outside bool
	// WhileArchived lets the op change an archived workspace.
	WhileArchived bool
	// WhileDeleting lets the op through while deletion has been requested.
	WhileDeleting bool
	Run           func(ctx context.Context, tx *Tx) (answer.Answer, error)
	// After, when set, runs once Do has an answer for a call that was
	// accepted: not refused, not a dry run, and not replayed from the log.
	After func(ctx context.Context)
}

// Tx is what an op gets. On the write path Conn is inside a transaction on
// the working copy; on the read path it is read-only (ReadOnly is true).
type Tx struct {
	Conn        *sql.Conn
	Caller      Caller
	Now         time.Time
	WorkspaceID string
	RequestID   string
	Why         string
	DryRun      bool
	ReadOnly    bool
	Wait        Wait

	explain   func(error) error
	counts    obs.Counts
	sources   map[string]bool
	unchanged bool
	quiet     bool
	seen      *sessions
	marks     seenMarks
}

// Via records an attribution note for v_log.via.
func (tx *Tx) Via(source string) {
	if source == "" {
		return
	}
	if tx.sources == nil {
		tx.sources = map[string]bool{}
	}
	tx.sources[source] = true
}

// Unchanged says the op succeeded and changed nothing. The write is rolled
// back like a dry run and no answer is kept for replay.
func (tx *Tx) Unchanged() { tx.unchanged = true }

// QuietRefusal lets the refusal this op is about to return travel like an
// Unchanged write: nothing uploaded, the row buffered, no answer kept.
func (tx *Tx) QuietRefusal() { tx.unchanged, tx.quiet = true, true }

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
