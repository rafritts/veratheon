package watch

import (
	"context"
	"fmt"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/roster"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// clusterAttention is how many refusals of one thing in a day make it
// something to look at first.
const clusterAttention = 3

// attention is what needs attention first, most pressing first, each with
// where to look; and the next calls for them.
func attention(ctx context.Context, tx *workspace.Tx, people *roster.People, decl7, threads int64) ([]string, []answer.Call, error) {
	var out []string
	var next []answer.Call
	var c cond
	c.add("outcome = 'refused'")
	c.add("at >= ?", store.FormatTime(tx.Now.Add(-24*time.Hour)))
	cs, err := clustersOf(ctx, tx, c)
	if err != nil {
		return nil, nil, err
	}
	var big []cluster
	for _, x := range cs {
		if x.n >= clusterAttention {
			big = append(big, x)
		}
	}
	for i, x := range big {
		if i == 3 {
			out = append(out, fmt.Sprintf("and %d more refusal clusters · watch op=refusals", len(big)-3))
			break
		}
		out = append(out, fmt.Sprintf("%s in the last 24 hours · watch op=refusals", x.line(people, tx.Now)))
	}
	if len(big) > 0 {
		next = append(next, answer.C("watch", "refusals"))
	}
	if threads > 0 {
		out = append(out, fmt.Sprintf("%s open: the human may be waiting", count(threads, "comment thread")))
	}
	qs, qn, err := queueAttention(ctx, tx, people)
	if err != nil {
		return nil, nil, err
	}
	out, next = append(out, qs...), append(next, qn...)
	failed, err := scalar(ctx, tx.Conn, "count failed calls", `SELECT count(*) FROM v_log WHERE outcome = 'failed' AND at >= ?`,
		store.FormatTime(tx.Now.Add(-24*time.Hour)))
	if err != nil {
		return nil, nil, err
	}
	if failed > 0 {
		out = append(out, fmt.Sprintf("%s failed inside the service in the last 24 hours · watch op=log outcome=failed", count(failed, "call")))
	}
	s, err := readShape(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	odd := inconsistencies(s)
	if len(odd) > 0 {
		out = append(out, fmt.Sprintf("%s in the structure · watch op=structure", count(int64(len(odd)), "inconsistency")))
	}
	if decl7 > 0 {
		out = append(out, fmt.Sprintf("%s in the last 7 days · watch op=declarations", count(decl7, "declaration")))
		next = append(next, answer.C("watch", "declarations", "since", "7d"))
	}
	return out, next, nil
}

// queueAttention is the queues' part: the stuck piles, and paused queues
// with work waiting.
func queueAttention(ctx context.Context, tx *workspace.Tx, people *roster.People) ([]string, []answer.Call, error) {
	qs, err := store.Queues(ctx, tx.Conn)
	if err != nil || len(qs) == 0 {
		return nil, nil, err
	}
	counts, err := store.AllQueueCounts(ctx, tx.Conn, tx.Now, "")
	if err != nil {
		return nil, nil, err
	}
	var out []string
	var next []answer.Call
	var stuck []string
	total, first := 0, ""
	for _, q := range qs {
		c := counts[q.Name]
		if c.Stuck > 0 {
			total += c.Stuck
			stuck = append(stuck, fmt.Sprintf("%s %d", q.Name, c.Stuck))
			if first == "" {
				first = q.Name
			}
		}
		if !q.PausedAt.IsZero() && c.Waiting+c.Later > 0 {
			out = append(out, fmt.Sprintf("queue %s paused %s by %s, %s waiting · queue op=change queue=%s paused=false",
				q.Name, ago(tx.Now, q.PausedAt), people.Name(q.PausedBy), count(int64(c.Waiting+c.Later), "item"), q.Name))
		}
	}
	if total > 0 {
		out = append([]string{fmt.Sprintf("%s on stuck piles: %s · queue op=read queue=%s state=stuck",
			count(int64(total), "queue item"), capJoin(stuck, 4), first)}, out...)
		next = append(next, answer.C("queue", "read", "queue", first, "state", "stuck"))
	}
	return out, next, nil
}
