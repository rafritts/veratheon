package record

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/membudget"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
)

// Table Rules are checked against the rows the call changed, as they stand
// after its last statement and before anything is kept, so a broken Rule
// refuses the whole call. The rows come from the pre-update hook; nothing
// is read again except to look for duplicates for a unique Rule.

var declareArg = verb.Arg{Name: "declare", Type: verb.String, Summary: "Break a table's Rule on purpose: your reason, recorded for the librarian; at most 500 bytes."}

func declareFrom(args verb.Args) (string, error) {
	d, err := args.String("declare")
	if err != nil {
		return "", err
	}
	d = strings.TrimSpace(d)
	if len(d) > rules.MaxReason {
		return "", obs.Ef(obs.BadRequest, nil, "argument declare is longer than %d bytes", rules.MaxReason)
	}
	return d, nil
}

// ruleVerdict is what the table Rules said about one call.
type ruleVerdict struct {
	results  []rules.Result
	tables   []string // changed tables, in order
	declare  string
	recorded []int64
}

func (v ruleVerdict) broken() []rules.Result { return rules.BrokenOnes(v.results) }

func (v ruleVerdict) stops() bool { return v.declare == "" && len(v.broken()) > 0 }

// finding is the checked: line for Rules.
func (v ruleVerdict) finding(kept bool) string {
	on := strings.Join(v.tables, ", ")
	if len(v.results) == 0 {
		if on == "" {
			return "none apply: no rows changed"
		}
		return "none on " + on
	}
	s := rules.Finding(v.results, v.declare != "" && len(v.broken()) > 0, kept) + " on " + on
	if v.declare != "" && len(v.broken()) == 0 {
		s += " (declare was not needed; nothing recorded)"
	}
	return s
}

// ruleHoldWait is how long a Rule check waits for memory.
const ruleHoldWait = 5 * time.Second

// checkRules checks every Rule on the tables whose rows the call changed.
func (s *session) checkRules(ctx context.Context, ex *execution, declare string) (ruleVerdict, error) {
	v := ruleVerdict{declare: declare}
	v.tables = append(v.tables, ex.changes.Tables()...)
	if len(v.tables) == 0 {
		return v, nil
	}
	all, err := rules.InForce(ctx, s.tx.Conn)
	if err != nil {
		return v, err
	}
	ruled := map[string]map[string]bool{}
	for _, r := range all {
		if r.On.Kind != rules.OnTable {
			continue
		}
		cols := ruled[r.On.Name]
		if cols == nil {
			cols = map[string]bool{}
			ruled[r.On.Name] = cols
		}
		for _, c := range append([]string{r.Params.Column}, r.Params.Columns...) {
			if c != "" {
				cols[strings.ToLower(c)] = true
			}
		}
	}
	// The rows the Rules read are held while they are checked, so they
	// are taken from the machine's memory budget as they are read.
	hold := membudget.Machine.Hold(ctx, ruleHoldWait, "rows a table Rule checks")
	defer hold.Release()
	finals, err := finalRows(ex.changes, ruled, hold.Grow)
	if err != nil {
		return v, err
	}
	for _, f := range finals {
		var mine []rules.Rule
		for _, r := range all {
			if r.On.Kind == rules.OnTable && r.On.Name == f.table {
				mine = append(mine, r)
			}
		}
		if len(mine) == 0 {
			continue
		}
		w, err := s.tableWrite(ctx, f)
		if err != nil {
			return v, err
		}
		res, err := rules.CheckTable(mine, w)
		if err != nil {
			return v, err
		}
		v.results = append(v.results, res...)
	}
	return v, nil
}

func (s *session) tableWrite(ctx context.Context, f tableFinal) (rules.TableWrite, error) {
	conn := s.tx.Conn
	cols, err := readColumns(ctx, conn, f.table)
	if err != nil {
		return rules.TableWrite{}, err
	}
	w := rules.TableWrite{Table: f.table, Removed: f.removed, Added: f.added}
	for _, c := range cols {
		w.Columns = append(w.Columns, c.name)
	}
	for _, r := range f.rows {
		w.Rows = append(w.Rows, rules.Row{Key: r.key, Values: r.values})
	}
	if w.RowsAfter, err = rowCount(ctx, conn, f.table); err != nil {
		return w, err
	}
	w.Shared = func(cols []string, row rules.Row) (bool, error) {
		var conds []string
		var args []any
		for _, c := range cols {
			v, ok := row.Values[c]
			if !ok {
				for k, kv := range row.Values {
					if strings.EqualFold(k, c) {
						v = kv
						break
					}
				}
			}
			if v == nil {
				return false, nil // NULLs never collide, as in a UNIQUE index
			}
			conds = append(conds, sqlquote.Name(c)+" = ?")
			args = append(args, v)
		}
		var n int
		err := conn.QueryRowContext(ctx, `SELECT count(*) FROM `+sqlquote.Name(f.table)+` WHERE `+strings.Join(conds, " AND "), args...).Scan(&n)
		if err != nil {
			return false, obs.E(obs.Internal, "look for duplicate rows", err)
		}
		return n > 1, nil
	}
	return w, nil
}

// declareRecorded stores one declaration per broken Rule, naming the
// change. A dry run records nothing.
func (v *ruleVerdict) declareRecorded(ctx context.Context, s *session, op string, changeID int64) error {
	if s.tx.DryRun || v.declare == "" {
		return nil
	}
	for _, r := range v.broken() {
		id, err := rules.Declare(ctx, s.tx.Conn, rules.Declaration{
			RuleID: r.Rule.ID, PrincipalID: s.tx.Caller.ID, At: s.tx.Now, Reason: v.declare,
			ItemKind: "table", Item: r.Rule.On.Name, Version: int(changeID), Verb: "record", Op: op, Wrong: r.Wrong,
		})
		if err != nil {
			return err
		}
		v.recorded = append(v.recorded, id)
	}
	return nil
}

// ruleRefusal is the answer to a call a table Rule stops: which Rule, who
// set it, the first rows that break it, what would satisfy it, and the
// call that breaks it on purpose.
func (s *session) ruleRefusal(ctx context.Context, v ruleVerdict, again func(extra ...string) (answer.Call, bool)) answer.Answer {
	broken := v.broken()
	var why string
	if len(broken) == 1 {
		r := broken[0].Rule
		why = fmt.Sprintf("This would break Rule %d on %s, set by %s: %q Nothing was changed.", r.ID, r.On, s.name(ctx, r.MadeBy), r.Statement)
	} else {
		why = fmt.Sprintf("This would break %d Rules (%s). Nothing was changed.", len(broken), ruleIDs(broken))
	}
	var missing []string
	var b strings.Builder
	for _, res := range broken {
		r := res.Rule
		missing = append(missing, fmt.Sprintf("Rule %d on %s (%s)", r.ID, r.On, r.Kind))
		fmt.Fprintf(&b, "Rule %d · on %s · %s · set by %s %s\n", r.ID, r.On, r.Requires(), s.name(ctx, r.MadeBy), answer.Ago(s.tx.Now, r.MadeAt))
		fmt.Fprintf(&b, "  says:        %q\n", r.Statement)
		fmt.Fprintf(&b, "  wrong:       %s\n", res.Wrong)
		fmt.Fprintf(&b, "  to satisfy:  %s\n", res.Fix.Text)
	}
	ref := &answer.Refusal{Code: obs.RuleBroken, Why: why, Missing: strings.Join(missing, "; ")}
	if c, ok := again("declare", "<why this must break the Rule>", "request_id", againRequestID(s.tx)); ok {
		ref.Fix = &c
		fmt.Fprintf(&b, "to break it on purpose: %s (your reason is recorded for the librarian)", c)
	} else {
		b.WriteString("to break it on purpose: send the same call again with declare=\"<why this must break the Rule>\" (your reason is recorded for the librarian)")
	}
	if s.tx.DryRun {
		b.WriteString("\ndry run: nothing was changed.")
	}
	return answer.Answer{Refusal: ref, Body: b.String()}
}

func ruleIDs(rs []rules.Result) string {
	parts := make([]string, len(rs))
	for i, r := range rs {
		parts[i] = fmt.Sprintf("Rule %d on %s", r.Rule.ID, r.Rule.On)
	}
	return strings.Join(parts, ", ")
}

// declaredLine is said above the status block when a Rule was broken on
// purpose.
func (v ruleVerdict) declaredLine() string {
	broken := v.broken()
	if v.declare == "" || len(broken) == 0 {
		return ""
	}
	recorded := "is recorded for the librarian"
	if len(v.recorded) == 0 {
		recorded = "would be recorded for the librarian"
	}
	return fmt.Sprintf("%s broken on purpose; your reason %s.", ruleIDs(broken), recorded)
}
