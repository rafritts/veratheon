package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/locate"
	"github.com/rafritts/veratheon/internal/mcp/record"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/rules"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

var describeOp = verb.Op{
	Name:    "describe",
	Summary: "Describe an area (area=<name>) or a table (table=<name>). table= with history=off|on turns a table's row history off or on.",
	Example: []string{"area", "general"},
	Args: []verb.Arg{
		{Name: "area", Type: verb.String, Summary: "An area to describe: finance."},
		{Name: "table", Type: verb.String, Summary: "A table to describe, or to toggle row history with history=."},
		{Name: "history", Type: verb.String, Summary: "With table=: off or on, whether the table's row changes are recorded."},
	},
	Build: buildDescribe,
}

func buildDescribe(args verb.Args) (verb.Work, error) {
	areaArg, err := args.String("area")
	if err != nil {
		return verb.Work{}, err
	}
	tableArg, err := args.String("table")
	if err != nil {
		return verb.Work{}, err
	}
	areaArg = strings.TrimSpace(areaArg)
	tableArg = strings.TrimSpace(tableArg)
	hasArea := areaArg != ""
	hasTable := tableArg != ""
	hasHistory := args.Has("history")

	switch {
	case hasArea && hasTable:
		return verb.Work{}, obs.E(obs.BadRequest, "send either area or table, not both", nil)
	case !hasArea && !hasTable:
		return verb.Work{}, obs.E(obs.BadRequest, "argument area or table is required", nil)
	case hasHistory && !hasTable:
		return verb.Work{}, obs.E(obs.BadRequest, "argument history requires table", nil)
	}

	if hasTable && hasHistory {
		h, err := args.Need("history")
		if err != nil || (h != "off" && h != "on") {
			return verb.Work{}, obs.E(obs.BadRequest, "argument history must be off or on", nil)
		}
		return verb.Work{Target: tableArg, Mutates: true, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return record.SetHistory(ctx, tx, tableArg, h == "on")
		}}, nil
	}

	if hasTable {
		return verb.Work{Target: tableArg, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return describeTable(ctx, tx, tableArg)
		}}, nil
	}

	name, err := cleanName("area", areaArg)
	if err != nil {
		return verb.Work{}, err
	}
	return verb.Work{Target: "area " + name, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		a, err := store.AreaByName(ctx, tx.Conn, name)
		if obs.CodeOf(err) == obs.NotFound {
			fix := answer.C("library", "view")
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Why: "There is no area named " + name + ".", Fix: &fix}}, nil
		}
		if err != nil {
			return answer.Answer{}, err
		}
		return describeArea(ctx, tx, a)
	}}, nil
}

func describeTable(ctx context.Context, tx *workspace.Tx, table string) (answer.Answer, error) {
	exists, err := store.TableExists(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	if !exists {
		fix := answer.C("record", "tables")
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Why: "There is no table named " + table + ".", Fix: &fix}}, nil
	}
	pl, err := locate.Table(ctx, tx, table)
	if err != nil {
		return answer.Answer{}, err
	}
	rec, _, err := store.TableRecordByName(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	histOn, err := store.TableHistoryOn(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	allRules, err := rules.InForce(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	var ruleLines []string
	for _, r := range allRules {
		if r.On.Kind == rules.OnTable && strings.EqualFold(r.On.Name, table) {
			ruleLines = append(ruleLines, fmt.Sprintf("Rule %d (%s: %s)", r.ID, r.Kind, r.Requires()))
		}
	}
	hist := "off"
	if histOn {
		hist = "on"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "library: table %s\n  where: %s\n  description: %s\n  row history: %s\n  Rules (%d): %s",
		table, pl.String(), orNone(rec.Description), hist, len(ruleLines), orNone(capList(ruleLines)))
	return answer.Answer{Body: b.String(), Next: []answer.Call{
		answer.C("record", "describe", "table", table),
		answer.C("record", "history", "table", table),
		answer.C("library", "view", "on", "table:"+table),
	}}, nil
}
