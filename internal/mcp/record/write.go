package record

import (
	"context"
	"database/sql"
	"github.com/rafritts/veratheon-tyrant/internal/sqlguard"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A call on the write path runs every statement inside a savepoint of its
// own, with the guard installed and the pre-update hook capturing changed
// rows. Then, knowing exactly what the statements did, it decides: a dry
// run, a risky change without its confirmation, an expect_rows that does
// not match or a change without a request_id is rolled back to the
// savepoint and answered with what would have happened; anything else is
// kept, and its history is written in the same transaction.

// execution is what the statements did, inside the savepoint.
type execution struct {
	changes *changeLog
	shapes  []shapeChange
	reads   map[string]bool
	writes  map[string]bool
	last    result // rows the last statement returned: a SELECT, a RETURNING
	took    time.Duration
	// confirmed is set when a risky change came with its valid code, which
	// is then spent.
	confirmed bool
	// ran is what each statement run was, for judging risk; skipped counts
	// a file's BEGIN and COMMIT, which the call's own transaction replaces.
	ran     []ranStmt
	skipped int
	rules   ruleVerdict
	// changeID names the change once it is kept; history says, for each
	// changed table, whether its row history is on.
	changeID int64
	history  map[string]bool
	// rows is how many rows a table rebuilt by a recovery holds.
	rows int64
}

type ranStmt struct {
	verb      string
	unbounded bool
}

func (e *execution) rowsChanged() int { return e.changes.Len() }

// drops reports whether the call drops a table or a column, before which a
// marked copy of the file is kept.
func (e *execution) drops() bool {
	for _, s := range e.shapes {
		if s.kind == "drop_table" || s.droppedColumn() {
			return true
		}
	}
	return false
}

func (r *records) runWrite(ctx context.Context, tx *workspace.Tx, p plan) (answer.Answer, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	if _, ref, err := s.withCatalogue(ctx, tx.Conn, &p); err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	restore, err := sqlite.Harden(ctx, tx.Conn, p.file != "")
	if err != nil {
		return answer.Answer{}, err
	}
	defer restore()
	if _, err := tx.Conn.ExecContext(ctx, `SAVEPOINT record`); err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "begin record savepoint", err)
	}
	log := newChangeLog()
	defer log.close()
	ex, refusal, err := s.execute(ctx, p, log)
	if err != nil || refusal != nil {
		if rerr := rollback(ctx, tx.Conn); rerr != nil {
			// SQLite rolled the whole transaction back: a statement that
			// writes was interrupted. Only the write path can say so.
			if refusal != nil && refusal.Code == obs.Timeout {
				return answer.Answer{Refusal: refusal}, obs.E(obs.Timeout, "statement interrupted by the time limit", rerr)
			}
			return answer.Answer{}, rerr
		}
		return answer.Answer{Refusal: refusal}, err
	}
	if ex.rules, err = s.checkRules(ctx, ex, p.declare); err != nil {
		_ = rollback(ctx, tx.Conn)
		return answer.Answer{}, err
	}
	if ex.rules.stops() {
		if rerr := rollback(ctx, tx.Conn); rerr != nil {
			return answer.Answer{}, rerr
		}
		return s.ruleRefusal(ctx, ex.rules, func(extra ...string) (answer.Call, bool) { return sameCall(p, extra...) }), nil
	}
	a, keep, err := r.decide(ctx, s, p, ex)
	if err != nil || !keep {
		if rerr := rollback(ctx, tx.Conn); rerr != nil {
			return answer.Answer{}, rerr
		}
		return a, err
	}
	if _, err := tx.Conn.ExecContext(ctx, `RELEASE record`); err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "release record savepoint", err)
	}
	// Where the change landed: a table that is gone afterwards (dropped,
	// or renamed, whose custody moves with it) is described as it was
	// before the registry follows the change; the rest as they are after,
	// so a new table names its creator as custodian.
	names := beforeNames(ex)
	before := map[string]string{}
	for _, t := range names {
		w, err := s.where(ctx, t)
		if err != nil {
			return answer.Answer{}, err
		}
		before[t] = w
	}
	if err := r.keep(ctx, s, p, ex); err != nil {
		return answer.Answer{}, err
	}
	where, err := s.whereNow(ctx, names, before)
	if err != nil {
		return answer.Answer{}, err
	}
	return s.changeAnswer(ctx, p, ex, where)
}

// beforeNames are the touched tables under the names they had before the
// call: a renamed table is where it was.
func beforeNames(ex *execution) []string {
	renamed := map[string]bool{}
	for _, sh := range ex.shapes {
		if sh.renamedTo != "" {
			renamed[sh.renamedTo] = true
		}
	}
	var out []string
	for _, t := range touchedTables(ex, nil) {
		if !renamed[t] {
			out = append(out, t)
		}
	}
	return out
}

func rollback(ctx context.Context, conn *sql.Conn) error {
	ctx = context.WithoutCancel(ctx)
	if _, err := conn.ExecContext(ctx, `ROLLBACK TO record`); err != nil {
		return obs.E(obs.Internal, "roll back record savepoint", err)
	}
	if _, err := conn.ExecContext(ctx, `RELEASE record`); err != nil {
		return obs.E(obs.Internal, "release record savepoint", err)
	}
	return nil
}

// execute runs the statements in order, stopping at the first that is
// refused or fails: they are applied all or none. A SQL file's statements
// are read one at a time, so a file of any size never sits in memory whole.
func (s *session) execute(ctx context.Context, p plan, log *changeLog) (*execution, *answer.Refusal, error) {
	conn := s.tx.Conn
	g, unguard, err := guard(conn, s.access)
	if err != nil {
		return nil, nil, err
	}
	defer unguard()
	capt, err := installCapture(conn, log)
	if err != nil {
		return nil, nil, err
	}
	defer removeCapture(conn)
	limit, n, next := callLimit, len(p.stmts), p.statements()
	if p.file != "" {
		limit, n, capt.limit = fileLimit, -1, fileCapturedBytes
	}
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	ex := &execution{changes: log, reads: map[string]bool{}, writes: map[string]bool{}}
	start := time.Now()
	catSrc := ""
	for i := 0; ; i++ {
		st, ok, err := next()
		if obs.CodeOf(err) == obs.TooLarge {
			return nil, &answer.Refusal{Code: obs.TooLarge, Why: "Statement " + strconv.Itoa(i+1) +
				" of the file is longer than 1 MB, the most one statement may be. " + nothingApplied(n)}, nil
		}
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			break
		}
		if p.file != "" && transactionControl(st) {
			ex.skipped++
			i--
			continue
		}
		if p.file != "" {
			if _, ref, err := s.prepareCatalogue(ctx, conn, &st, i, n, &catSrc); err != nil || ref != nil {
				return nil, ref, err
			}
		}
		var before map[string]tableShape
		if st.shapes() {
			if before, err = readShapes(ctx, conn); err != nil {
				return nil, nil, err
			}
		}
		keep := 0
		if i == n-1 {
			keep = p.rows
			if p.fit {
				keep = maxRows
			}
		}
		if c, ok := createTarget(st); ok && !strings.EqualFold(c.schema, "temp") &&
			(c.schema != "" && !strings.EqualFold(c.schema, "main") || !s.access.Placed(c.name)) {
			return nil, s.unplacedCreate(p, i, n, c), nil
		}
		capt.start(i)
		r := g.change(limited, st, keep)
		capt.stop()
		switch {
		case r.denial != nil:
			ref, err := s.denied(ctx, st, i, n, r.denial)
			return nil, ref, err
		case r.stopped:
			return nil, timedOutAfter(i, n, limit), nil
		case r.err != nil:
			ref, err := s.failed(ctx, &p, st, i, n, r.err)
			if err == nil && isForeignKeyFailure(r.err) {
				err = s.explainForeignKey(limited, g, st.text, nil, ref)
			}
			return nil, ref, err
		}
		touched, complete, err := capt.take()
		if err != nil {
			return nil, nil, obs.E(obs.Internal, "read changed rows", err)
		}
		if !complete {
			return nil, &answer.Refusal{Code: obs.TooLarge, Why: which(i, n) +
				" changes more rows than one call can carry (their values pass " + mb(capt.limit) + "). " + nothingApplied(n) +
				" Split it with a WHERE into smaller changes."}, nil
		}
		if before != nil {
			log.shapeChanged(i)
		}
		if err := log.columns(ctx, conn, touched, i); err != nil {
			return nil, nil, err
		}
		verb, _ := st.main()
		// Cloned: a file's statement is a slice of the chunk it was read in,
		// which the verb would otherwise keep, and with it the whole file.
		ex.ran = append(ex.ran, ranStmt{verb: strings.Clone(verb), unbounded: st.unbounded()})
		for _, t := range r.eff.Reads() {
			ex.reads[t] = true
		}
		for _, t := range r.eff.Writes() {
			ex.writes[t] = true
		}
		// SQLite looks inside a view only when it is read, so a new view is
		// read once here, as its maker, before it is allowed to stand.
		for _, c := range r.eff.Changes {
			if c.Kind != sqlguard.CreateView {
				continue
			}
			if d := g.guard.CheckView(ctx, c.Name); d != nil {
				ref, err := s.denied(ctx, st, i, n, d)
				return nil, ref, err
			}
		}
		switch {
		case before != nil:
			after, err := readShapes(ctx, conn)
			if err != nil {
				return nil, nil, err
			}
			changed := diffShapes(before, after, r.eff)
			if ref := s.checkRenames(changed, i, n); ref != nil {
				return nil, ref, nil
			}
			ex.shapes = append(ex.shapes, changed...)
		case len(r.eff.Changes) > 0:
			return nil, nil, obs.E(obs.Internal, "a statement not read as a change of shape changed shape", nil)
		}
		if i == n-1 {
			ex.last = r
		}
	}
	if len(ex.ran) == 0 {
		return nil, &answer.Refusal{Code: obs.BadRequest, Why: "The file holds no statement to run. Nothing was changed."}, nil
	}
	ex.took = time.Since(start)
	return ex, nil, nil
}

// statements reads the call's statements one at a time.
func (p plan) statements() func() (statement, bool, error) {
	if p.next != nil {
		return p.next
	}
	i := 0
	return func() (statement, bool, error) {
		if i == len(p.stmts) {
			return statement{}, false, nil
		}
		i++
		return p.stmts[i-1], true, nil
	}
}

func mb(n int) string { return strconv.Itoa(n>>20) + " MB" }

// checkRenames applies to a rename what the authorizer cannot see: SQLite
// reports only the table being renamed, not its new name. The new name
// must be one the caller could create, and never a reserved one.
func (s *session) checkRenames(changes []shapeChange, i, n int) *answer.Refusal {
	for _, c := range changes {
		if c.kind != "rename_table" {
			continue
		}
		low := strings.ToLower(c.renamedTo)
		if strings.HasPrefix(low, "v_") || strings.HasPrefix(low, "sqlite_") || strings.HasPrefix(low, "pragma_") {
			return &answer.Refusal{Code: obs.SQLNotAllowed, Why: which(i, n) + " renames " + c.table + " to " + c.renamedTo +
				", a reserved name (v_, sqlite_ and pragma_ are Veratheon's and SQLite's). " + nothingApplied(n)}
		}
		if !s.access.CanCreate(c.renamedTo) {
			r := &answer.Refusal{Code: obs.NoWriteGrant,
				Why: which(i, n) + " renames " + c.table + " to " + c.renamedTo + ", a name you could not create. " + nothingApplied(n)}
			if a, ok := s.access.AreaOf(c.renamedTo); ok {
				r.Missing = "write on area " + a.Name
				r.Fix = askFor(r.Missing)
			} else {
				r.Why = which(i, n) + " renames " + c.table + " to " + c.renamedTo + ", a name no area's table prefix covers: a table in no area could be read by nobody but the librarian. " + nothingApplied(n)
			}
			if p := s.access.CreatablePrefixes(); len(p) > 0 {
				r.Why += " You can name tables starting with " + strings.Join(p, ", ") + "."
			}
			return r
		}
	}
	return nil
}
