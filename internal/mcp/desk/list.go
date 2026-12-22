package desk

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var listOp = verb.Op{
	Name:    "list",
	Summary: "Your own requests, open first. The librarian and above see every open request, oldest first.",
	Build: func(verb.Args) (verb.Work, error) {
		return verb.Work{Target: "desk", Run: list}, nil
	},
}

// Resolves reports whether a principal of rank r resolves the desk.
func Resolves(r store.Rank) bool {
	return r == store.RankLibrarian || r == store.RankChiefOfStaff || r == store.RankHuman
}

func list(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	all := Resolves(tx.Caller.Rank)
	f := store.DeskFilter{FiledBy: tx.Caller.ID, Limit: MaxList}
	title := "desk: your requests"
	if all {
		f = store.DeskFilter{OpenOnly: true, Limit: MaxList}
		title = "desk: open requests, oldest first"
	}
	rows, total, err := store.DeskList(ctx, tx.Conn, f)
	if err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsReturned: int64(len(rows))})
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%d of %d)", title, len(rows), total)
	if len(rows) == 0 {
		if all {
			b.WriteString("\n  none open: nothing is waiting on you")
		} else {
			b.WriteString("\n  none: when you need a Grant or anything else from the librarian, file it with desk op=file")
		}
	}
	var next []answer.Call
	for _, d := range rows {
		b.WriteString("\n  " + line(d, people.Who(tx, d.FiledBy), tx.Now))
		// A bot is not offered a resolve it would be refused (resolve.go).
		if all && len(next) < 3 && (d.HumanOnly == "" || tx.Caller.Kind == store.KindHuman) {
			decision := "done"
			if d.WantLevel != "" {
				decision = "granted"
			}
			next = append(next, answer.C("desk", "resolve", "id", Ref(d.ID), "decision", decision, "note", "…"))
		}
	}
	if total > len(rows) {
		if all {
			b.WriteString("\n  … resolve these and list again for the rest")
		} else {
			fmt.Fprintf(&b, "\n  … and %d older", total-len(rows))
		}
	}
	if all && len(rows) > 0 {
		b.WriteString("\n  decide by the workspace's Convention on Grants; decision=granted makes the Grant a request names, in the same call")
	}
	if !all {
		next = append(next, answer.C("desk", "file", "ask", "…", "why", "…"))
	}
	return answer.Answer{Body: b.String(), Next: next}, nil
}
