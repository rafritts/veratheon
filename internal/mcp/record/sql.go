package record

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Rows shown by a select: the default, and the most a bot may ask for.
const (
	defaultRows = limits.RowsShown
	maxRows     = limits.RowsShownMax
	// maxStatements is the most statements one call may send.
	maxStatements = limits.StatementsPerCall
)

func (r *records) sqlOp() verb.Op {
	return verb.Op{
		Name: "sql",
		Summary: "Run SQL under your Grants. A select shows the exact count, the columns, a profile of a large result and the first rows; " +
			"a change shows rows changed per table and needs a request_id (new for each change, the same on a retry). A risky change is previewed and needs confirm=. " +
			"A long SQL file: size= gives an upload address, then file= runs it as one transaction.",
		Example: []string{"sql", "CREATE TABLE general_carriers (id INTEGER PRIMARY KEY, name TEXT NOT NULL)", "request_id", "c1"},
		Args: []verb.Arg{
			{Name: "sql", Type: verb.String, Summary: "SQLite's SQL: one statement, or several separated by ; run as one transaction. A new table is named with its area's table prefix (general_carriers lands in general/); an area is not a schema."},
			{Name: "rows", Type: verb.Integer, Summary: "Rows to show, at most 200. Unsent: a result of up to 200 rows comes whole while it fits one answer; a larger one shows 20 and a profile."},
			{Name: "expect_rows", Type: verb.Integer, Summary: "Apply only if exactly this many rows would change."},
			{Name: "confirm", Type: verb.String, Summary: "The code a risky change's preview gave."},
			declareArg,
			{Name: "file", Type: verb.String, Summary: "An uploaded SQL file's id, in place of sql."},
			{Name: "size", Type: verb.Integer, Summary: "To upload a SQL file: its size in bytes."},
		},
		// find teaches q=, and bots carry it over to a select.
		Aliases: map[string]string{"q": "sql"},
		Build:   r.buildSQL,
	}
}

// plan is a call of op=sql as Build understood it.
type plan struct {
	text  string
	stmts []statement
	read  bool
	rows  int
	// fit is set when rows= was not sent: a result of at most maxRows
	// rows is read whole and shown as far as the answer's budget goes; a
	// larger one shows its first rows (rows) and a profile.
	fit     bool
	expect  int // -1 when not sent
	confirm string
	declare string
	// file is the upload id of a SQL file run in place of text; its
	// statements are read from it one at a time by next.
	file string
	next func() (statement, bool, error)
}

func (r *records) buildSQL(args verb.Args) (verb.Work, error) {
	text, err := args.String("sql")
	if err != nil {
		return verb.Work{}, err
	}
	declare, err := declareFrom(args)
	if err != nil {
		return verb.Work{}, err
	}
	if args.Has("file") || args.Has("size") {
		if strings.TrimSpace(text) != "" {
			return verb.Work{}, obs.E(obs.BadRequest, "argument sql cannot be sent with file or size: a call runs one or the other", nil)
		}
		return r.buildFile(args, declare)
	}
	if strings.TrimSpace(text) == "" {
		return verb.Work{}, obs.E(obs.BadRequest, "argument sql is required", nil)
	}
	if len(text) > sqlite.MaxStatementBytes {
		return verb.Work{}, obs.E(obs.TooLarge, "argument sql is over 1 MB: send it as several calls", nil)
	}
	p := plan{text: text, expect: -1, declare: declare, fit: !args.Has("rows")}
	if p.rows, err = args.Int("rows", defaultRows); err != nil {
		return verb.Work{}, err
	}
	if p.rows < 1 || p.rows > maxRows {
		return verb.Work{}, obs.E(obs.BadRequest, "argument rows must be from 1 to 200", nil)
	}
	if args.Has("expect_rows") {
		if p.expect, err = args.Int("expect_rows", 0); err != nil {
			return verb.Work{}, err
		}
		if p.expect < 0 {
			return verb.Work{}, obs.E(obs.BadRequest, "argument expect_rows must be 0 or more", nil)
		}
	}
	if p.confirm, err = args.String("confirm"); err != nil {
		return verb.Work{}, err
	}
	p.stmts = split(text)
	switch {
	case len(p.stmts) == 0:
		return verb.Work{}, obs.E(obs.BadRequest, "argument sql holds no statement", nil)
	case len(p.stmts) > maxStatements:
		return verb.Work{}, obs.E(obs.TooLarge, "argument sql holds more than 100 statements: send them as several calls", nil)
	}
	p.read = true
	for _, s := range p.stmts {
		p.read = p.read && s.reads()
	}
	if p.read && p.expect >= 0 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument expect_rows is for a change, and this sql only reads", nil)
	}
	return verb.Work{Target: subject(p.stmts), Mutates: !p.read, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		obs.CallFrom(ctx).SetShape(StatementShape(p.text))
		if tx.ReadOnly {
			return runRead(ctx, tx, p)
		}
		return r.runWrite(ctx, tx, p)
	}}, nil
}
