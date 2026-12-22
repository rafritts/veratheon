package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	recordop "github.com/rafritts/veratheon-tyrant/internal/mcp/record"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// fromSQLArg turns rows into items in one call: a sweeper built items=
// by hand from a query's result.
var fromSQLArg = verb.Arg{Name: "from_sql", Type: verb.String, Summary: "Instead of items=: one SELECT, up to 100 rows, an item per row. Column id is the key (table/id from one table, with #table/id in the payload), title the title, the rest the payload as JSON. An id already added adds nothing."}

// fromSQL runs the select of queue op=add from_sql= and makes an item of
// each row: the id column is the key (table/id when the select reads one
// table, which also puts #table/id in the payload as a reference), a
// title column the title, and every other column goes in the payload as
// JSON. The select runs under the caller's Grants through record op=sql's
// guard; more rows than one add takes are refused, not cut.
func fromSQL(ctx context.Context, tx *workspace.Tx, text string) ([]newItem, *answer.Refusal, error) {
	rows, ref, err := recordop.Select(ctx, tx, text, limits.ItemsPerAdd)
	if err != nil || ref != nil {
		return nil, ref, err
	}
	if rows.Total > limits.ItemsPerAdd {
		return nil, &answer.Refusal{Code: obs.TooLarge, Why: fmt.Sprintf(
			"The select returns %d rows, and one add takes at most %d. Nothing was added. Narrow it with WHERE or LIMIT %d and add again: an id already added adds nothing.",
			rows.Total, limits.ItemsPerAdd, limits.ItemsPerAdd)}, nil
	}
	idCol, titleCol := -1, -1
	for k, c := range rows.Cols {
		switch strings.ToLower(c) {
		case "id":
			idCol = k
		case "title":
			titleCol = k
		}
	}
	if idCol < 0 {
		fix := answer.C("queue", "add", "queue", "…", "from_sql", "SELECT id, … AS title FROM … WHERE …")
		return nil, &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: "from_sql= needs a column named id: it is each item's key. Nothing was added."}, nil
	}
	table := ""
	if len(rows.Tables) == 1 {
		table = rows.Tables[0]
	}
	var ins []newItem
	for k, row := range rows.Rows {
		id := recordop.Cell(row[idCol])
		if id == "" {
			return nil, &answer.Refusal{Code: obs.BadRequest,
				Why: fmt.Sprintf("Row %d of the select has no id. Nothing was added.", k+1)}, nil
		}
		m := map[string]any{"key": id}
		var payload strings.Builder
		payload.WriteString("{")
		put := func(name string, v any) {
			if payload.Len() > 1 {
				payload.WriteString(", ")
			}
			n, _ := json.Marshal(name)
			b, err := json.Marshal(v)
			if err != nil {
				b, _ = json.Marshal(recordop.Cell(v))
			}
			payload.Write(n)
			payload.WriteString(": ")
			payload.Write(b)
		}
		if table != "" {
			m["key"] = table + "/" + id
			put("row", "#"+table+"/"+id)
		}
		for c, v := range row {
			switch c {
			case titleCol:
				m["title"] = answer.Clip(strings.TrimSpace(recordop.Cell(v)), limits.ItemTitleBytes)
				continue
			case idCol:
				if table != "" {
					continue
				}
			}
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			put(rows.Cols[c], v)
		}
		payload.WriteString("}")
		m["payload"] = payload.String()
		in, err := readNew("from_sql row", k, m)
		if err != nil {
			return nil, nil, err
		}
		ins = append(ins, in)
	}
	return ins, nil, nil
}
