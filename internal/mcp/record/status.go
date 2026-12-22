package record

import (
	"context"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var statusOp = verb.Op{
	Name:    "status",
	Summary: "The cheap \"did this change?\" call for a table: rows, last change (who, when, rows), last change of shape. since= says whether it changed since then.",
	Args: []verb.Arg{
		{Name: "table", Type: verb.String, Required: true, Summary: "The table."},
		{Name: "since", Type: verb.String, Summary: "A time, or the request_id of a change of yours."},
	},
	Build: func(args verb.Args) (verb.Work, error) {
		table, err := args.Need("table")
		if err != nil {
			return verb.Work{}, err
		}
		since, err := args.String("since")
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: table, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return runStatus(ctx, tx, table, strings.TrimSpace(since))
		}}, nil
	},
}

var sinceLayouts = []string{time.RFC3339Nano, "2006-01-02T15:04:05.000Z", "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"}

// sinceTime reads since: a time, or one of the caller's request ids.
func sinceTime(ctx context.Context, tx *workspace.Tx, since string) (time.Time, bool, error) {
	for _, l := range sinceLayouts {
		if t, err := time.Parse(l, since); err == nil {
			return t.UTC(), true, nil
		}
	}
	return store.CallTime(ctx, tx.Conn, tx.Caller.ID, since)
}

func runStatus(ctx context.Context, tx *workspace.Tx, table, since string) (answer.Answer, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	if r, err := s.table(ctx, table, grants.Read); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	n, err := rowCount(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	all, err := store.RowActivitySince(ctx, tx.Conn, table, time.Time{})
	if err != nil {
		return answer.Answer{}, err
	}
	parts := []string{table + " · " + plural(int(n), "row")}
	if all.Rows == 0 {
		parts = append(parts, "no row changes recorded")
	} else {
		parts = append(parts, "last change: "+s.name(ctx, all.LastBy)+", "+answer.Ago(tx.Now, all.LastAt)+", "+
			plural(all.LastRows, "row")+" ("+strings.ReplaceAll(all.LastOps, ",", ", ")+")")
	}
	last, found, err := store.LastSchemaChange(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	if found {
		parts = append(parts, "last change of shape: "+strings.ReplaceAll(last.Kind, "_", " ")+" by "+s.name(ctx, last.PrincipalID)+", "+answer.Ago(tx.Now, last.At))
	}
	body := strings.Join(parts, " · ")
	if since != "" {
		at, ok, err := sinceTime(ctx, tx, since)
		if err != nil {
			return answer.Answer{}, err
		}
		if !ok {
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest,
				Why: "since must be a time such as 2026-11-26T09:00:00Z, or the request_id of a change you made with record op=sql; this is neither."}}, nil
		}
		act, err := store.RowActivitySince(ctx, tx.Conn, table, at)
		if err != nil {
			return answer.Answer{}, err
		}
		shapeSince := found && last.At.After(at)
		switch {
		case act.Rows == 0 && !shapeSince:
			body += "\nunchanged since " + store.FormatTime(at)
		default:
			line := "changed since " + store.FormatTime(at) + ": "
			if act.Rows > 0 {
				line += plural(act.Rows, "row") + " in " + plural(act.Calls, "call")
			}
			if shapeSince {
				if act.Rows > 0 {
					line += ", and "
				}
				line += "its shape (" + strings.ReplaceAll(last.Kind, "_", " ") + ")"
			}
			body += "\n" + line
		}
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	a := answer.Answer{Body: body, Next: []answer.Call{answer.C("record", "describe", "table", table)}}
	if a.Where, err = s.where(ctx, table); err != nil {
		return answer.Answer{}, err
	}
	if a.Recent, err = s.recent(ctx, []string{table}); err != nil {
		return answer.Answer{}, err
	}
	return a, nil
}
