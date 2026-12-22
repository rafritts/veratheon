package record

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlguard"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// which says which statement, when there is more than one.
func which(i, n int) string {
	if n == 1 {
		return "The statement"
	}
	if n < 0 {
		return fmt.Sprintf("Statement %d of the file", i+1)
	}
	return fmt.Sprintf("Statement %d of %d", i+1, n)
}

func nothingApplied(n int) string {
	if n == 1 {
		return "Nothing was changed."
	}
	return "None of the statements were applied: they run as one, all or nothing."
}

// denied is the refusal for what the authorizer refused, in the
// documented shape: what is missing, what the caller does hold and
// through what, the custodian, and how to ask. The desk verb does not
// exist yet, so asking is said in words.
func (s *session) denied(ctx context.Context, st statement, i, n int, d *sqlguard.Denial) (*answer.Refusal, error) {
	r := &answer.Refusal{Code: d.Code}
	switch d.Code {
	case obs.SQLNotAllowed:
		what := d.Reason
		if d.Target != "" {
			what += " (" + d.Target + ")"
		}
		r.Why = which(i, n) + " cannot be run here: " + what + ". " + nothingApplied(n)
		if t := strings.ToLower(d.Target); strings.HasPrefix(t, "v_") || strings.Contains(t, "(v_") {
			r.Why += " Veratheon's own tables are reached only through its verbs."
		}
		if d.Reason == sqlguard.CatalogueReason || d.Reason == sqlguard.TableListReason {
			fix := answer.C("record", "tables")
			r.Fix = &fix
		}
		return r, nil
	case obs.RankRequired:
		r.Why = which(i, n) + " makes or removes a view (" + d.Target + "), which the librarian does. " + nothingApplied(n)
		fix := answer.C("desk", "file", "ask", "I need a view of "+d.Target, "why", "…")
		r.Fix = &fix
		return r, nil
	}
	verb, _ := st.main()
	exists, err := store.TableExists(ctx, s.tx.Conn, d.Target)
	if err != nil {
		return nil, err
	}
	if verb == "CREATE" && d.Code == obs.NoWriteGrant && (!exists || indexStatement(st)) {
		return s.cannotCreate(ctx, st, i, n, d.Target)
	}
	level := map[obs.Code]grants.Level{obs.NoReadGrant: grants.Read, obs.NoWriteGrant: grants.Write}[d.Code]
	if d.Code == obs.NoManageGrant {
		level = grants.Manage
	}
	dec, err := s.tx.Decide(level, grants.Table(d.Target))
	if err != nil {
		return nil, err
	}
	r.Missing = level.String() + " on table " + d.Target
	r.Have = have(dec)
	if r.Custodian, err = s.custodian(ctx, d.Target); err != nil {
		return nil, err
	}
	lead := which(i, n)
	if len(st.toks) == 0 {
		lead = "This call"
	}
	r.Why = fmt.Sprintf("%s needs %s on table %s, and no Grant gives you that. %s", lead, level, d.Target, nothingApplied(n))
	r.Fix = askFor(r.Missing)
	return r, nil
}

func indexStatement(st statement) bool {
	for _, t := range st.toks[:min(4, len(st.toks))] {
		if t.upper() == "INDEX" {
			return true
		}
	}
	return false
}

// cannotCreate is the refusal for a table the caller may not create:
// either it lacks write on the area whose prefix the name falls under, or
// no area's prefix covers the name at all.
func (s *session) cannotCreate(ctx context.Context, st statement, i, n int, table string) (*answer.Refusal, error) {
	r := &answer.Refusal{Code: obs.NoWriteGrant}
	area, ok := s.access.AreaOf(table)
	if !ok {
		r.Why = fmt.Sprintf("%s creates %s, but no area's table prefix covers that name, so it cannot be created. %s", which(i, n), table, nothingApplied(n))
		if p := s.access.CreatablePrefixes(); len(p) > 0 {
			r.Why += " You can create tables whose names start with " + strings.Join(p, ", ") + "."
		}
		r.Missing = "write on an area whose table prefix covers " + table
		fix := answer.C("desk", "file", "ask", "I need an area whose tables may be named like "+table, "why", "…")
		r.Fix = &fix
		return r, nil
	}
	dec, err := s.tx.Decide(grants.Write, grants.Area(area.Name))
	if err != nil {
		return nil, err
	}
	r.Missing = "write on area " + area.Name
	r.Have = have(dec)
	c, _, err := store.CustodyOfPath(ctx, s.tx.Conn, area.Folder)
	if err != nil {
		return nil, err
	}
	if r.Custodian, err = s.custodianNamed(ctx, c.Custodian); err != nil {
		return nil, err
	}
	r.Why = fmt.Sprintf("%s creates %s, which falls under area %s (tables named %s…), and you do not hold write on that area. %s",
		which(i, n), table, area.Name, area.TablePrefix, nothingApplied(n))
	if p := s.access.CreatablePrefixes(); len(p) > 0 {
		r.Why += " You can create tables whose names start with " + strings.Join(p, ", ") + "."
	}
	r.Fix = askFor(r.Missing)
	return r, nil
}

// askFor is the desk call that asks for a missing Grant, which the
// librarian or the human grants in one call.
func askFor(missing string) *answer.Call {
	c := answer.AskForGrant(missing)
	return &c
}

// have says what a decision found the caller holds: "read, through group
// cs-reps", or "nothing here".
func have(d grants.Decision) string {
	if d.Held == grants.None {
		return "nothing here"
	}
	via := "through " + d.Via
	switch d.Via {
	case "custody":
		via = "as its custodian"
	case "rank":
		via = "by your rank"
	case "guest tables":
		via = "through your own guest tables"
	}
	return d.Held.String() + ", " + via
}

var sqliteNoise = regexp.MustCompile(`^(SQL logic error|constraint failed|datatype mismatch|authorization denied|input/output error): |\s*\(\d+\)$`)

// sqliteMessage is SQLite's own words for a failed statement, without the
// driver's decoration. It is the bot's own statement being described, so
// the bot may read it; it never goes into a log.
func sqliteMessage(err error) string {
	if m := sizeMessage(err); m != "" {
		return m
	}
	msg := err.Error()
	for {
		m := sqliteNoise.ReplaceAllString(msg, "")
		if m == msg {
			return msg
		}
		msg = m
	}
}

var noSuch = regexp.MustCompile(`(?:no such (table|column): ?|has no column named )([^\s,]+)`)

// failed is the refusal for a statement SQLite would not run: its message,
// the closest names the caller can read (for a column, the columns of the
// tables it names, and the call put right), and, when a table it names has
// just changed shape, who changed it and when. p is the call, nil when the
// statement was not sent as one.
func (s *session) failed(ctx context.Context, p *plan, st statement, i, n int, err error) (*answer.Refusal, error) {
	if sqlite.IsFull(err) {
		return nil, err // the plan's file size cap: the workspace layer explains it
	}
	if r := sizeRefusal(err, i, n); r != nil {
		return r, nil
	}
	msg := sqliteMessage(err)
	r := &answer.Refusal{Code: obs.BadRequest,
		Why: fmt.Sprintf("SQLite could not run %s: %s. %s", strings.ToLower(which(i, n)[:1])+which(i, n)[1:], msg, nothingApplied(n))}
	tables, err := s.namedTables(ctx, st)
	if err != nil {
		return nil, err
	}
	if m := noSuch.FindStringSubmatch(msg); m != nil {
		missing := unquote(strings.TrimPrefix(m[2], "main."))
		if j := strings.LastIndex(missing, "."); j >= 0 {
			missing = missing[j+1:]
		}
		if m[1] == "table" {
			names, err := s.readableTables(ctx)
			if err != nil {
				return nil, err
			}
			if r.Closest = nearest(missing, names, 3); len(r.Closest) == 0 {
				fix := answer.C("find", "", "q", missing, "kind", "table,row")
				r.Fix = &fix
			}
		} else if err := s.columnHelp(ctx, p, st, n, missing, tables, r); err != nil {
			return nil, err
		}
	}
	if strings.Contains(msg, "FOREIGN KEY constraint failed") {
		// SQLite does not say which key. explainForeignKey names the value
		// when it can find it; the keys of the tables named stand in when
		// it cannot.
		var keys []string
		for _, t := range tables {
			ks, err := readForeignKeys(ctx, s.tx.Conn, t)
			if err != nil {
				return nil, err
			}
			for _, k := range ks {
				keys = append(keys, t+": "+k.describe())
			}
		}
		if len(keys) > 0 {
			r.Why += " The foreign keys of the tables it names: " + strings.Join(keys, "; ") +
				". A value must match a row there, and a row others point at cannot be removed while they do."
		}
		return r, nil
	}
	if !shapeError.MatchString(msg) {
		return r, nil
	}
	// A name or column count that no longer fits: a recent change of shape
	// is the likely reason, so say who made it.
	for _, t := range tables {
		c, found, err := store.LastSchemaChange(ctx, s.tx.Conn, t)
		if err != nil {
			return nil, err
		}
		if found && s.tx.Now.Sub(c.At) < 24*time.Hour {
			r.Why += fmt.Sprintf(" %s changed the shape of %s %s (%s).", s.name(ctx, c.PrincipalID), t, answer.Ago(s.tx.Now, c.At), strings.ReplaceAll(c.Kind, "_", " "))
		}
	}
	return r, nil
}

// explainForeignKey replaces the list of keys in a foreign key refusal
// with the references the statement would have left pointing at nothing:
// "crm_tickets.customer_id 402 has no row in crm_customers".
func (s *session) explainForeignKey(ctx context.Context, g *guarded, q string, args []any, r *answer.Refusal) error {
	if r == nil {
		return nil
	}
	set, err := probeForeignKeys(ctx, s.tx.Conn, g, q, args)
	if err != nil || set.empty() {
		return err
	}
	if i := strings.Index(r.Why, " The foreign keys of the tables it names: "); i >= 0 {
		r.Why = r.Why[:i]
	}
	r.Why += " It would leave " + strings.Join(set.lines(), "; ") +
		". A value must match a row of the table it points at (load or add that row first, or correct the value), and a row others point at cannot be removed while they do."
	return nil
}

// shapeError matches SQLite's messages for a statement that does not fit
// a table's shape, the only failures a change of shape can explain.
var shapeError = regexp.MustCompile(`no such (table|column|index)|has no column named|has \d+ columns but|values for \d+ columns|no column named`)

// namedTables are the readable tables whose names appear in the statement.
func (s *session) namedTables(ctx context.Context, st statement) ([]string, error) {
	all, err := store.BotTables(ctx, s.tx.Conn)
	if err != nil {
		return nil, err
	}
	exists := map[string]bool{}
	for _, t := range all {
		exists[strings.ToLower(t)] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, t := range st.toks {
		if t.kind != tkWord && t.kind != tkQuoted {
			continue
		}
		name := unquote(t.text)
		if exists[strings.ToLower(name)] && !seen[name] && s.readable(name) {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out, nil
}

func (s *session) readableTables(ctx context.Context) ([]string, error) {
	all, err := store.BotTables(ctx, s.tx.Conn)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, t := range all {
		if s.readable(t) {
			out = append(out, t)
		}
	}
	return out, nil
}

// timedOut is the refusal for a statement stopped by the time limit.
func timedOut(i, n int) *answer.Refusal { return timedOutAfter(i, n, callLimit) }

func timedOutAfter(i, n int, limit time.Duration) *answer.Refusal {
	return &answer.Refusal{Code: obs.Timeout, Why: fmt.Sprintf(
		"%s ran past the time limit of %s per call and was stopped. %s Narrow it with a WHERE or a LIMIT, or ask for a count first.",
		which(i, n), limit, nothingApplied(n))}
}
