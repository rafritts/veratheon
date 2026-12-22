package record

import (
	"context"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/sqlguard"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// maxDescription is the longest description a table may have.
const maxDescription = limits.DescriptionBytes

var describeOp = verb.Op{
	Name: "describe",
	Summary: "One table: columns with types and keys, indexes, rows, description, custodian, who else holds Grants, last change of shape. " +
		"description=\"…\" sets the description (needs manage).",
	Args: []verb.Arg{
		{Name: "table", Type: verb.String, Required: true, Summary: "The table."},
		{Name: "description", Type: verb.String, Summary: "Sets what the table is for, at most 2000 bytes; needs manage."},
	},
	Build: func(args verb.Args) (verb.Work, error) {
		table, err := args.Need("table")
		if err != nil {
			return verb.Work{}, err
		}
		desc, err := args.String("description")
		if err != nil {
			return verb.Work{}, err
		}
		set := args.Has("description")
		if len(desc) > maxDescription {
			return verb.Work{}, obs.E(obs.TooLarge, "argument description is over 2000 characters", nil)
		}
		return verb.Work{Target: table, Mutates: set, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			if set {
				return setDescription(ctx, tx, table, strings.TrimSpace(desc))
			}
			return runDescribe(ctx, tx, table)
		}}, nil
	},
}

// table checks that a table exists and the caller may act on it at level;
// a refusal comes back as the answer to give.
func (s *session) table(ctx context.Context, table string, level grants.Level) (*answer.Refusal, error) {
	exists, err := store.TableExists(ctx, s.tx.Conn, table)
	if err != nil {
		return nil, err
	}
	if !exists {
		names, err := s.readableTables(ctx)
		if err != nil {
			return nil, err
		}
		r := &answer.Refusal{Code: obs.NotFound, Why: "There is no table named " + table + " that you can read.", Closest: nearest(table, names, 3)}
		fix := answer.C("record", "tables")
		if len(r.Closest) == 0 {
			// No name is near: the bot may hold a word from the rows, not
			// the table's name.
			fix = answer.C("find", "", "q", table, "kind", "table,row")
		}
		r.Fix = &fix
		return r, nil
	}
	if err := s.tx.Allow(level, grants.Table(table)); err != nil {
		if !grantRefusal(err) {
			return nil, err
		}
		code := map[grants.Level]obs.Code{grants.Read: obs.NoReadGrant, grants.Write: obs.NoWriteGrant, grants.Manage: obs.NoManageGrant}[level]
		return s.denied(ctx, statement{}, 0, 1, &sqlguard.Denial{Code: code, Target: table})
	}
	return nil, nil
}

func runDescribe(ctx context.Context, tx *workspace.Tx, table string) (answer.Answer, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	if r, err := s.table(ctx, table, grants.Read); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	cols, err := readColumns(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	n, err := rowCount(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	shapes, err := readShapes(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	sh := shapes[table]
	var lines []string
	kind := "table"
	if sh.view {
		kind = "view"
	}
	lines = append(lines, kind+" "+table+" · "+plural(int(n), "row")+" · "+plural(len(cols), "column"))
	rec, found, err := store.TableRecordByName(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	switch {
	case found && rec.Description != "":
		lines = append(lines, "description: "+rec.Description)
	default:
		lines = append(lines, "description: none yet")
	}
	lines = append(lines, "columns:")
	for _, c := range cols {
		if c.hidden == 1 {
			continue
		}
		lines = append(lines, "  "+columnText(c, sh.keys))
	}
	for _, k := range sh.keys {
		if len(k.from) > 1 {
			lines = append(lines, "  "+k.text())
		}
	}
	if len(sh.indexes) > 0 {
		lines = append(lines, "indexes:")
		for _, i := range sh.indexes {
			l, _ := shorten(oneLine(i), 200)
			lines = append(lines, "  "+l)
		}
	}
	rl, err := tableRulesLine(ctx, tx, table)
	if err != nil {
		return answer.Answer{}, err
	}
	lines = append(lines, rl)
	cust, err := s.custodian(ctx, table)
	if err != nil {
		return answer.Answer{}, err
	}
	holders, err := store.GrantHoldersOfTable(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	g := "none"
	if len(holders) > 0 {
		g = strings.Join(holders, ", ")
	}
	lines = append(lines, "custodian: "+cust, "Grants held by: "+g)
	last, found, err := store.LastSchemaChange(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	if found {
		lines = append(lines, "last change of shape: "+strings.ReplaceAll(last.Kind, "_", " ")+" by "+s.name(ctx, last.PrincipalID)+", "+answer.Ago(tx.Now, last.At))
	} else {
		lines = append(lines, "last change of shape: none recorded")
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	a := answer.Answer{Body: strings.Join(lines, "\n")}
	if a.Where, err = s.where(ctx, table); err != nil {
		return answer.Answer{}, err
	}
	if a.Recent, err = s.recent(ctx, []string{table}); err != nil {
		return answer.Answer{}, err
	}
	a.Next = append(a.Next, sqlCall("SELECT * FROM "+sqlquote.Name(table)), answer.C("record", "status", "table", table))
	if s.may(grants.Manage, table) && (!found || rec.Description == "") {
		a.Next = append(a.Next, answer.C("record", "describe", "table", table, "description", "…"))
	}
	return a, nil
}

func setDescription(ctx context.Context, tx *workspace.Tx, table, desc string) (answer.Answer, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	if r, err := s.table(ctx, table, grants.Manage); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	area := ""
	if a, ok := s.access.AreaOf(table); ok {
		area = a.Name
	}
	if !tx.DryRun {
		if err := store.SetTableDescription(ctx, tx.Conn, table, area, desc, tx.Now); err != nil {
			return answer.Answer{}, err
		}
	}
	st := &answer.Status{Did: "record describe  " + table + "  (description set)"}
	if st.Where, err = s.where(ctx, table); err != nil {
		return answer.Answer{}, err
	}
	d, _ := shorten(oneLine(desc), 120)
	st.Changed = "description: " + d
	if desc == "" {
		st.Changed = "description cleared"
	}
	st.Checked.Add("Rules", "none checked: a description changes no rows, and a table's Rules check its rows")
	st.NoUndo = "set the description again to change it"
	if tx.DryRun {
		return answer.Answer{Body: "dry run: nothing was changed. The description would be: " + d}, nil
	}
	return answer.Answer{Status: st, Next: []answer.Call{answer.C("record", "tables")}}, nil
}

// tableRulesLine is the Rules in force on a table, each with its number and
// what it requires: they check every change to its rows.
func tableRulesLine(ctx context.Context, tx *workspace.Tx, table string) (string, error) {
	all, err := rules.InForce(ctx, tx.Conn)
	if err != nil {
		return "", err
	}
	var on []string
	for _, r := range all {
		if r.On.Kind == rules.OnTable && strings.EqualFold(r.On.Name, table) {
			on = append(on, "Rule "+strconv.FormatInt(r.ID, 10)+" ("+r.Requires()+")")
		}
	}
	if len(on) == 0 {
		return "Rules: none on this table", nil
	}
	return "Rules: " + strings.Join(on, "; ") + ", checked on every change to its rows", nil
}
