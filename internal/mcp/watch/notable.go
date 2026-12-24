package watch

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/roster"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/workspace"
)

// largeChange is how many rows one call must change to be notable.
const largeChange = 100

// notableSince lists what should not be missed in the window, and the calls
// that look closer.
func notableSince(ctx context.Context, tx *workspace.Tx, people *roster.People, f filter) ([]string, []answer.Call, error) {
	var out []string
	var next []answer.Call
	since := f.from.UTC().Format("2006-01-02T15:04")
	changes, err := structureIn(ctx, tx, f)
	if err != nil {
		return nil, nil, err
	}
	if len(changes) > 0 {
		var lines []string
		for i := max(0, len(changes)-3); i < len(changes); i++ {
			lines = append(lines, changes[i].line(people, tx.Now))
		}
		out = append(out, fmt.Sprintf("structure: %s (%s); latest: %s", count(int64(len(changes)), "change"), byKind(changes), strings.Join(lines, "; ")))
		next = append(next, answer.C("watch", "structure", "since", since))
	}
	w := windowCond(f, "at")
	var decl, rules int64
	if err := tx.Conn.QueryRowContext(ctx, `SELECT count(*), count(DISTINCT rule_id) FROM v_declarations`+w.where(), w.args...).Scan(&decl, &rules); err != nil {
		return nil, nil, obs.E(obs.Internal, "count declarations", err)
	}
	if decl > 0 {
		out = append(out, fmt.Sprintf("%s against %s", count(decl, "declaration"), count(rules, "Rule")))
		next = append(next, answer.C("watch", "declarations", "since", since))
	}
	cs, err := clustersOf(ctx, tx, f.cond().with("outcome = 'refused'"))
	if err != nil {
		return nil, nil, err
	}
	for i, x := range cs {
		if x.n < clusterAttention {
			break
		}
		if i == 3 {
			out = append(out, "more refusal clusters: watch op=refusals")
			break
		}
		out = append(out, "refused: "+x.line(people, tx.Now))
	}
	if len(cs) > 0 {
		next = append([]answer.Call{answer.C("watch", "refusals", "since", since)}, next...)
	}
	big := f.cond().with("rows_changed >= ?", largeChange)
	var n, most int64
	var who string
	if err := tx.Conn.QueryRowContext(ctx, `SELECT count(*), coalesce(max(rows_changed), 0),
		coalesce((SELECT coalesce(principal_id, '') FROM v_log`+big.where()+` ORDER BY rows_changed DESC, at DESC LIMIT 1), '') FROM v_log`+big.where(),
		append(append([]any{}, big.args...), big.args...)...).Scan(&n, &most, &who); err != nil {
		return nil, nil, obs.E(obs.Internal, "count large changes", err)
	}
	if n > 0 {
		out = append(out, fmt.Sprintf("%s changed %d rows or more; the largest, %s rows, by %s", count(n, "call"), largeChange, num(most), nameOf(people, who)))
	}
	return out, next, nil
}

func sortStrings(s []string) { sort.Strings(s) }
