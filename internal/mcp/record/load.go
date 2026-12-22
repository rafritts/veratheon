package record

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/upload"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// record op=load takes the rows of an uploaded CSV or JSON file into a
// table, all or nothing. Each row is an INSERT of ours run as the caller,
// so a load meets the same Grants, guard, row history and table Rules as
// the INSERT a bot would write, under the 60-second limit of large work.

// maxReasons is how many refused rows a load names.
const maxReasons = 5

func (r *records) loadOp() verb.Op {
	return verb.Op{
		Name: "load",
		Summary: "Take the rows of an uploaded CSV or JSON file into a table, all or nothing; the file's column names map to the table's. " +
			"Send size= first for an upload address, then file=. dry_run checks every row without loading.",
		Example: []string{"table", "general_leads", "size", "2048"},
		Args: []verb.Arg{
			{Name: "table", Type: verb.String, Required: true, Summary: "The table to add rows to."},
			{Name: "file", Type: verb.String, Summary: "The uploaded file's id."},
			{Name: "size", Type: verb.Integer, Summary: "To get an upload address: the file's size in bytes."},
			{Name: "format", Type: verb.String, Summary: "csv or json; read from the file when left out."},
			declareArg,
		},
		Build: r.buildLoad,
	}
}

type loadArgs struct {
	table, file, format, declare string
}

func (r *records) buildLoad(args verb.Args) (verb.Work, error) {
	var l loadArgs
	var err error
	if l.table, err = args.Need("table"); err != nil {
		return verb.Work{}, err
	}
	l.table = strings.TrimSpace(l.table)
	if l.file, err = args.String("file"); err != nil {
		return verb.Work{}, err
	}
	if l.format, err = args.String("format"); err != nil {
		return verb.Work{}, err
	}
	l.format = strings.ToLower(strings.TrimSpace(l.format))
	if l.format != "" && l.format != "csv" && l.format != "json" {
		return verb.Work{}, obs.E(obs.BadRequest, "argument format must be csv or json", nil)
	}
	if l.declare, err = declareFrom(args); err != nil {
		return verb.Work{}, err
	}
	if l.file == "" {
		n, err := args.Int("size", 0)
		if err != nil {
			return verb.Work{}, err
		}
		if !args.Has("size") {
			return verb.Work{}, obs.E(obs.BadRequest, "argument file or size is required: size= gives an address to upload the file to", nil)
		}
		size, err := upload.Size(n)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: l.table, Outside: true, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return r.loadAddress(ctx, tx, l, size)
		}}, nil
	}
	if !blobs.IsUploadID(l.file) {
		return verb.Work{}, obs.E(obs.BadRequest, "argument file must be the id an upload address came with, such as u0123456789abcdef01234567", nil)
	}
	u := &upload.Spent{Files: r.files, ID: l.file}
	return verb.Work{Target: l.table, Mutates: true, After: u.After, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		u.WS = tx.WorkspaceID
		a, err := r.runLoad(ctx, tx, l)
		u.Kept = a.Status != nil
		return a, err
	}}, nil
}

func (l loadArgs) call(extra ...string) answer.Call {
	args := []string{"table", l.table, "file", l.file}
	if l.format != "" {
		args = append(args, "format", l.format)
	}
	return answer.C("record", "load", append(args, extra...)...)
}

func (r *records) loadAddress(ctx context.Context, tx *workspace.Tx, l loadArgs, size int64) (answer.Answer, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	if ref, err := s.table(ctx, l.table, grants.Write); err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	typ := "text/csv"
	if l.format == "json" {
		typ = "application/json"
	}
	return upload.Address(ctx, r.files, tx.WorkspaceID, size, typ, "rows for "+l.table, func(id string) answer.Call {
		l.file = id
		return l.call("request_id", newRequestID())
	})
}

// loading is what reading and inserting the file found.
type loading struct {
	format      string
	read        int
	refused     int
	mismatches  int
	missingRows int // refused for a value with no row to point at
	reasons     []string
	missing     missingSet
	matched     []string // the table's columns the file fills
}

func (g *loading) refuse(rec fileRecord, why string, mismatch bool) {
	g.refused++
	if mismatch {
		g.mismatches++
	}
	if len(g.reasons) < maxReasons {
		g.reasons = append(g.reasons, rec.label()+": "+why)
	}
}

func (r *records) runLoad(ctx context.Context, tx *workspace.Tx, l loadArgs) (answer.Answer, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	if ref, err := s.table(ctx, l.table, grants.Write); err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	if tx.RequestID == "" && !tx.DryRun {
		fix := l.call("request_id", newRequestID())
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: RequestIDRule + " Nothing was loaded."}}, nil
	}
	begin := answer.C("record", "load", "table", l.table, "size", "<the file's size in bytes>")
	rc, _, ref, err := upload.Open(ctx, r.files, tx.WorkspaceID, l.file, begin)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	defer rc.Close()
	cols, err := readColumns(ctx, tx.Conn, l.table)
	if err != nil {
		return answer.Answer{}, err
	}
	a, err := s.newApplier(ctx, fileLimit, fileCapturedBytes)
	if err != nil {
		return answer.Answer{}, err
	}
	defer a.close()
	g, ref, err := s.insertFile(ctx, a, l, rc, cols)
	if err != nil || ref != nil {
		if rerr := a.finish(ctx, false); rerr != nil {
			if ref != nil && ref.Code == obs.Timeout {
				return answer.Answer{Refusal: ref}, obs.E(obs.Timeout, "load interrupted by the time limit", rerr)
			}
			if err == nil {
				err = rerr
			}
		}
		return answer.Answer{Refusal: ref}, err
	}
	stop := func(ans answer.Answer) (answer.Answer, error) {
		if err := a.finish(ctx, false); err != nil {
			return answer.Answer{}, err
		}
		return ans, nil
	}
	if g.refused > 0 {
		return stop(loadRefusal(l, g))
	}
	ex := a.ex
	if ex.rules, err = s.checkRules(ctx, ex, l.declare); err != nil {
		_, _ = stop(answer.Answer{})
		return answer.Answer{}, err
	}
	if ex.rules.stops() {
		return stop(s.ruleRefusal(ctx, ex.rules, func(extra ...string) (answer.Call, bool) { return l.call(extra...), true }))
	}
	if tx.DryRun {
		body := fmt.Sprintf("dry run: nothing was loaded. All %s of the file would go into %s (%s); Rules: %s.",
			plural(g.read, "row"), l.table, strings.ToUpper(g.format), ex.rules.finding(false))
		return stop(answer.Answer{Body: body, Next: []answer.Call{l.call("request_id", againRequestID(tx))}})
	}
	if err := a.finish(ctx, true); err != nil {
		return answer.Answer{}, err
	}
	text := fmt.Sprintf("load file %s into %s (%s, %s)", l.file, l.table, g.format, plural(g.read, "row"))
	if err := s.keepChange(ctx, ex, change{kind: store.ChangeLoad, statement: text, op: "load"}); err != nil {
		return answer.Answer{}, err
	}
	return s.loadAnswer(ctx, l, g, ex, cols)
}

// insertFile reads the file and inserts each row. A row that cannot go in
// is counted and the rest are still tried, so the answer names every kind
// of problem at once; the caller then loads nothing.
func (s *session) insertFile(ctx context.Context, a *applier, l loadArgs, rc interface{ Read([]byte) (int, error) }, cols []column) (*loading, *answer.Refusal, error) {
	rr, format, err := newRecordReader(rc, l.format)
	g := &loading{format: format}
	var bf badFile
	if errors.As(err, &bf) {
		return g, &answer.Refusal{Code: obs.BadRequest, Why: "The file cannot be read: " + bf.why + ". Nothing was loaded."}, nil
	}
	if err != nil {
		return g, nil, err
	}
	byName := map[string]column{}
	for _, c := range cols {
		if c.hidden == 0 {
			byName[strings.ToLower(c.name)] = c
		}
	}
	type prepared struct {
		q    string
		cols []column
	}
	stmts := map[string]prepared{}
	filled := map[string]bool{}
	keys, err := readForeignKeys(ctx, s.tx.Conn, l.table)
	if err != nil {
		return g, nil, err
	}
	for {
		rec, ok, err := rr.next()
		if errors.As(err, &bf) {
			return g, &answer.Refusal{Code: obs.BadRequest, Why: "The file cannot be read: " + bf.why + ". Nothing was loaded."}, nil
		}
		if err != nil {
			return g, nil, obs.E(obs.StoreUnreachable, "read an uploaded file", err)
		}
		if !ok {
			break
		}
		g.read++
		sig := strings.Join(rec.names, "\x00")
		p, seen := stmts[sig]
		if !seen {
			var names []string
			for _, n := range rec.names {
				c, ok := byName[strings.ToLower(n)]
				if !ok {
					return g, unknownColumn(l.table, n, cols), nil
				}
				p.cols = append(p.cols, c)
				names = append(names, sqlquote.Name(c.name))
				filled[c.name] = true
			}
			p.q = `INSERT INTO ` + sqlquote.Name(l.table) + ` (` + strings.Join(names, ", ") + `) VALUES (` + marks(len(names)) + `)`
			if len(names) == 0 {
				p.q = `INSERT INTO ` + sqlquote.Name(l.table) + ` DEFAULT VALUES`
			}
			stmts[sig] = p
		}
		vals := make([]any, len(rec.values))
		bad := ""
		for i, v := range rec.values {
			conv, why := convert(v, affinity(p.cols[i].typ), format == "csv")
			if why != "" && bad == "" {
				bad = p.cols[i].name + " " + why
			}
			vals[i] = conv
		}
		if bad != "" {
			g.refuse(rec, bad, true)
			continue
		}
		res, err := a.exec(ctx, p.q, vals...)
		if err != nil {
			return g, nil, err
		}
		switch {
		case res.denial != nil:
			return g, res.denial, nil
		case res.stopped:
			return g, &answer.Refusal{Code: obs.Timeout, Why: fmt.Sprintf("The load ran past its time limit of %s at row %d and was stopped. "+
				"Nothing was loaded. Split the file and load it in parts.", fileLimit, rec.line)}, nil
		case res.overCap:
			return g, &answer.Refusal{Code: obs.TooLarge, Why: "The file's rows pass " + mb(fileCapturedBytes) +
				" of values, more than one load carries. Nothing was loaded. Split the file and load it in parts."}, nil
		case res.err != nil && isForeignKeyFailure(res.err):
			if err := g.refuseMissing(ctx, s, l.table, keys, rec, p.cols, vals, res.err); err != nil {
				return g, nil, err
			}
		case res.err != nil:
			g.refuse(rec, sqliteMessage(res.err), false)
		}
	}
	for _, c := range cols {
		if filled[c.name] {
			g.matched = append(g.matched, c.name)
		}
	}
	return g, nil, nil
}

// refuseMissing names the values a row points with at no row: the column,
// the value and the table it is not in.
func (g *loading) refuseMissing(ctx context.Context, s *session, table string, keys []foreignKey, rec fileRecord, cols []column, vals []any, failure error) error {
	byCol := make(map[string]any, len(cols))
	for i, c := range cols {
		byCol[strings.ToLower(c.name)] = vals[i]
	}
	missing, err := missingParents(ctx, s.tx.Conn, table, keys, byCol)
	if err != nil {
		return err
	}
	if len(missing) == 0 {
		g.refuse(rec, sqliteMessage(failure), false)
		return nil
	}
	g.missingRows++
	why := make([]string, len(missing))
	for i, m := range missing {
		why[i] = m.String()
		g.missing.add(m)
	}
	g.refuse(rec, strings.Join(why, "; "), false)
	return nil
}

func unknownColumn(table, name string, cols []column) *answer.Refusal {
	var names []string
	for _, c := range cols {
		if c.hidden == 0 {
			names = append(names, c.name)
		}
	}
	return &answer.Refusal{Code: obs.BadRequest, Closest: nearest(name, names, 3),
		Why: fmt.Sprintf("The file has a column %q, which %s does not have. Its columns are %s. Rename it in the file, or add the column first. Nothing was loaded.",
			name, table, strings.Join(names, ", "))}
}

func loadRefusal(l loadArgs, g *loading) answer.Answer {
	why := fmt.Sprintf("Nothing was loaded: %s of the file's %s cannot go into %s, and a load is all or nothing.",
		count(int64(g.refused)), plural(g.read, "row"), l.table)
	var b strings.Builder
	fmt.Fprintf(&b, "rows refused: %s", count(int64(g.refused)))
	var kinds []string
	if g.mismatches > 0 {
		kinds = append(kinds, count(int64(g.mismatches))+" of them type mismatches")
	}
	if g.missingRows > 0 {
		kinds = append(kinds, count(int64(g.missingRows))+" pointing at a row that is not there")
	}
	if len(kinds) > 0 {
		b.WriteString(" (" + strings.Join(kinds, ", ") + ")")
	}
	if g.refused > len(g.reasons) {
		fmt.Fprintf(&b, ", the first %d:", len(g.reasons))
	} else {
		b.WriteString(":")
	}
	for _, r := range g.reasons {
		b.WriteString("\n  " + r)
	}
	if !g.missing.empty() {
		b.WriteString("\nvalues with no row to point at, over the whole file:")
		for _, line := range g.missing.lines() {
			b.WriteString("\n  " + line)
		}
		b.WriteString("\nA row is checked against its parent table as it goes in: load the parent table's rows first, or correct the values.")
	}
	b.WriteString("\nRow N is the Nth row of data in the file, not counting a header line. " +
		"Correct those rows in the file, upload it again, and load it.")
	fix := answer.C("record", "load", "table", l.table, "size", "<the corrected file's size in bytes>")
	return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Why: why, Fix: &fix}, Body: b.String()}
}

func (s *session) loadAnswer(ctx context.Context, l loadArgs, g *loading, ex *execution, cols []column) (answer.Answer, error) {
	tables, err := byTable(ctx, s.tx.Conn, ex.changes, 1)
	if err != nil {
		return answer.Answer{}, err
	}
	where, err := s.where(ctx, l.table)
	if err != nil {
		return answer.Answer{}, err
	}
	st := &answer.Status{Did: fmt.Sprintf("record load  %s into %s from file %s (%s)", plural(g.read, "row"), l.table, l.file, g.format), Where: where}
	st.Changed = changedLine(ex, tables)
	var missing []string
	for _, c := range cols {
		if c.hidden == 0 && !contains(g.matched, c.name) {
			missing = append(missing, c.name)
		}
	}
	rows := fmt.Sprintf("%s read, all added; the file fills %s", count(int64(g.read)), strings.Join(g.matched, ", "))
	if len(missing) > 0 {
		rows += "; left to their defaults: " + strings.Join(missing, ", ")
	}
	st.Checked.Add("rows", rows)
	st.Checked.Add("Rules", ex.rules.finding(true))
	if st.Recent, err = s.recent(ctx, []string{l.table}); err != nil {
		return answer.Answer{}, err
	}
	s.undoLine(ex, st)
	a := answer.Answer{Status: st, Next: []answer.Call{
		answer.C("record", "status", "table", l.table, "since", store.FormatTime(s.tx.Now)),
		answer.C("record", "history", "table", l.table)}}
	if d := ex.rules.declaredLine(); d != "" {
		a.Body = d
	}
	return a, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
