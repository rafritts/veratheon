package look

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/record"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
)

// Three of five bots looked at a table, saw its columns and no rows, and
// spent a call on record op=sql to see what a row looks like. A table's
// view shows its first few rows, each on one line as a row's view writes
// it (id 42 · company Northwind), every value cut short.
const (
	peekRows  = 5
	peekCell  = 40  // runes of one value
	peekLine  = 240 // runes of one row's line
	peekWidth = maxColumns
)

// tableRows is the rows block of a table's view: its first rows, read as
// record op=sql reads them (record.BrowseRows, under the caller's guard on
// the read path), and the call that reads more. "" when the table is
// empty or the read is refused: the view then shows none.
func (v *viewer) tableRows(ctx context.Context, table string) (string, error) {
	p, refusal, err := record.BrowseRows(ctx, v.tx, record.Browse{Table: table, Limit: peekRows})
	if err != nil || refusal != nil || len(p.Rows) == 0 {
		return "", err
	}
	more := answer.C("record", "sql", "sql", refs.TableSelect(table)).String()
	head := fmt.Sprintf("rows: first %d of %d; %s for more", len(p.Rows), p.Total, more)
	if int64(len(p.Rows)) >= p.Total {
		head = fmt.Sprintf("rows: all %d", p.Total)
	}
	var b strings.Builder
	b.WriteString("\n  " + head)
	for _, row := range p.Rows {
		var cells []string
		for i, val := range row {
			if i == peekWidth {
				cells = append(cells, strconv.Itoa(len(row)-peekWidth)+" more")
				break
			}
			cells = append(cells, p.Columns[i].Name+" "+answer.Clip(cellText(val), peekCell))
		}
		b.WriteString("\n    " + answer.Clip(strings.Join(cells, " · "), peekLine))
	}
	return b.String(), nil
}

// cellText is one value as a row line shows it.
func cellText(val any) string {
	switch x := val.(type) {
	case nil:
		return "null"
	case []byte:
		return fmt.Sprintf("(%d bytes)", len(x))
	case string:
		return x
	}
	return fmt.Sprint(val)
}

// rowArgs are the arguments a bot sent to look meaning to page or filter a
// table's rows; closer sent look at=#table limit=30.
var rowArgs = map[string]bool{"limit": true, "rows": true, "n": true, "offset": true, "where": true, "order": true, "columns": true, "sql": true}

// unknownShow points such an argument, sent with at=#table, at record
// op=sql, which reads rows any way they are wanted.
func unknownShow(args verb.Args, unknown []string) (string, answer.Call, bool) {
	at, _ := args["at"].(string)
	table := strings.TrimPrefix(strings.TrimSpace(at), "#")
	if table == "" || strings.ContainsAny(table, "/ @") {
		return "", answer.Call{}, false
	}
	for _, u := range unknown {
		if rowArgs[u] {
			why := fmt.Sprintf("look does not take %q: look at a table shows its first %d rows; record op=sql reads any rows of it, as many as you ask for. Nothing was done.", u, peekRows)
			return why, answer.C("record", "sql", "sql", refs.TableSelect(table)), true
		}
	}
	return "", answer.Call{}, false
}
