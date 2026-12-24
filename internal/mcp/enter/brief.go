package enter

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/comment"
	"github.com/rafritts/veratheon/internal/mcp/issue"
	"github.com/rafritts/veratheon/internal/mcp/queue"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

const (
	libraryFolder  = "library/"
	maxConventions = 10
	maxAreas       = 12
)

func (e *enter) briefing(ctx context.Context, conn *sql.Conn, who workspace.Caller, at time.Time) (string, []answer.Call, error) {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	if err := standing(ctx, conn, line); err != nil {
		return "", nil, err
	}

	if who.Kind == store.KindHuman {
		line("You are %s (workspace owner, full access).", who.Name)
	} else {
		line("You are %s (workspace agent, full access).", who.Name)
	}

	waiting, err := comment.Waiting(ctx, conn, who)
	if err != nil {
		return "", nil, err
	}
	if waiting > 0 {
		line("\n%s: comment op=list for=me", waitingPhrase(waiting))
	}
	plate, plateCalls, err := issue.Plate(ctx, conn, who, at)
	if err != nil {
		return "", nil, err
	}
	if plate != "" {
		line("\n%s", plate)
	}
	work, workCalls, err := queue.Plate(ctx, conn, who, at)
	if err != nil {
		return "", nil, err
	}
	if work != "" {
		line("\n%s", work)
		if hint, err := takeHint(ctx, conn, workCalls); err != nil {
			return "", nil, err
		} else if hint != "" {
			line("%s", hint)
		}
	}
	plateCalls = append(plateCalls, workCalls...)

	conventions, err := writeConventions(ctx, conn, line)
	if err != nil {
		return "", nil, err
	}
	if err := whereThingsGo(ctx, conn, line); err != nil {
		return "", nil, err
	}
	if err := writeReference(ctx, conn, who, line); err != nil {
		return "", nil, err
	}

	var next []answer.Call
	if waiting > 0 {
		next = append(next, answer.C("comment", "list", "for", "me"))
	}
	next = append(next, plateCalls...)
	if conventions == 0 {
		next = append(next, answer.C("enter", "guide"))
	}
	return strings.TrimRight(b.String(), "\n"), next, nil
}

func whereThingsGo(ctx context.Context, conn *sql.Conn, line func(string, ...any)) error {
	areas, err := store.Areas(ctx, conn)
	if err != nil {
		return err
	}
	var shared []string
	example := ""
	for _, a := range areas {
		if a.Archived || store.WorkArea(a.Name) {
			continue
		}
		if len(shared) < maxAreas {
			tables := "no tables"
			if a.TablePrefix != "" {
				tables = "tables " + a.TablePrefix + "…"
				if example == "" || a.Name != store.AreaGeneral {
					example = a.TablePrefix
				}
			}
			shared = append(shared, fmt.Sprintf("  %-12s %-16s %s", a.Folder, tables, a.Purpose))
		}
	}
	line("\nAreas (put notes, docs, and tables in the area whose purpose fits, else general/):")
	for _, s := range shared {
		line("%s", s)
	}
	if example != "" {
		line("A table takes its area's prefix (CREATE TABLE %sleads); an area is not a schema (%s.leads fails).",
			example, strings.TrimSuffix(example, "_"))
	}
	return nil
}

func waitingPhrase(n int) string {
	if n == 1 {
		return "1 comment is waiting for you"
	}
	return fmt.Sprintf("%d comments are waiting for you", n)
}
