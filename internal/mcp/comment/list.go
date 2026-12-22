package comment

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

// MaxList is the most threads one list shows.
const MaxList = 20

var listOp = verb.Op{
	Name:    "list",
	Summary: "The board, one line per thread, oldest open first. for=me: threads naming you or your group, or assigned to you.",
	Args: []verb.Arg{
		{Name: "for", Type: verb.String, Summary: "me or @name."},
		{Name: "on", Type: verb.String, Summary: "path, path L4-6, folder/, area, #table/42, @bot, or board."},
		{Name: "state", Type: verb.String, Summary: "open, done or all."},
		{Name: "by", Type: verb.String, Summary: "human, bot or @name."},
		{Name: "from", Type: verb.Integer, Summary: "Threads to skip."},
	},
	Build: func(args verb.Args) (verb.Work, error) {
		var s [4]string
		for i, name := range []string{"for", "on", "state", "by"} {
			v, err := args.String(name)
			if err != nil {
				return verb.Work{}, err
			}
			s[i] = v
		}
		from, err := args.Int("from", 0)
		if err != nil {
			return verb.Work{}, err
		}
		f, err := ParseFilter(s[0], s[1], s[2], s[3], from)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "comments", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return list(ctx, tx, f)
		}}, nil
	},
}

func list(ctx context.Context, tx *workspace.Tx, f Filter) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	board, ref, err := Query(ctx, tx, people, f, MaxList)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "comments: %s (%d of %d)", title(f), len(board.Items), board.Total)
	for _, it := range board.Items {
		b.WriteString("\n  " + Line(tx, people, it))
	}
	if len(board.Items) == 0 {
		b.WriteString("\n  " + empty(f))
	}
	rest := board.Total - f.From - len(board.Items)
	if rest > 0 {
		fmt.Fprintf(&b, "\n  … %d more: %s", rest, moreCall(f, f.From+len(board.Items)))
	}
	if board.Hidden > 0 {
		fmt.Fprintf(&b, "\n  and %s on things you do not have the Grant to read, not shown", answer.Count(board.Hidden, "thread"))
	}
	tx.Count(obs.Counts{RowsReturned: int64(len(board.Items))})
	var next []answer.Call
	for _, it := range board.Items {
		if len(next) == 3 {
			break
		}
		next = append(next, answer.C("comment", "read", "id", Ref(it.Thread.ID)))
	}
	if rest > 0 {
		next = append(next, moreCall(f, f.From+len(board.Items)))
	}
	if len(board.Items) == 0 && f.For == "me" {
		next = append(next, answer.C("comment", "list"))
	}
	next = append(next, answer.C("comment", "add", "body", "…"))
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// Line is one thread on the board: id, state, anchor, who started it and
// when, its first line, its replies, and who it is assigned to.
func Line(tx *workspace.Tx, people *roster.People, it Item) string {
	first := it.Comments[0]
	s := fmt.Sprintf("%-4s %-4s %s  %s, %s: %q", Ref(it.Thread.ID), it.Thread.State, it.Anchor.Label,
		author(tx, people, first), answer.Ago(tx.Now, first.CreatedAt), answer.Clip(firstLine(first.Body), 70))
	if n := replies(it.Comments); n > 0 {
		s += " · " + repliesText(n)
	}
	if a := assigneeLabel(people, it.Thread); a != "" {
		s += " · assigned " + a
	}
	return s
}

// author names a comment's writer: "the human", "you", or a bot's name.
func author(tx *workspace.Tx, people *roster.People, c store.Comment) string {
	if c.Kind == store.HumanComment && c.Author != tx.Caller.ID {
		return "the human"
	}
	return people.Who(tx, c.Author)
}

func replies(cs []store.Comment) int { return len(cs) - 1 }

func repliesText(n int) string {
	if n == 1 {
		return "1 reply"
	}
	return itoa(n) + " replies"
}

func title(f Filter) string {
	var parts []string
	switch {
	case f.For == "me":
		parts = append(parts, "waiting for you")
	case f.For != "":
		parts = append(parts, "for "+f.For)
	}
	if f.By != "" {
		parts = append(parts, "started by "+f.By)
	}
	state := f.State
	if state == "" {
		state = store.ThreadOpen
	}
	order := "oldest first"
	if state == "all" {
		order = "open oldest first, then done"
	} else if state == store.ThreadDone {
		order = "most recently done first"
	}
	if state != "all" {
		parts = append([]string{state}, parts...)
	}
	return strings.Join(parts, ", ") + ", " + order
}

func empty(f Filter) string {
	if f.For == "me" {
		return "none: nothing is waiting for you. The human tells you when they leave comments; comment op=list shows the whole board."
	}
	return "none"
}

// moreCall is the same list from further on.
func moreCall(f Filter, from int) answer.Call {
	var pairs []string
	for _, kv := range [][2]string{{"for", f.For}, {"on", f.OnText}, {"state", f.State}, {"by", f.By}} {
		if kv[1] != "" {
			pairs = append(pairs, kv[0], kv[1])
		}
	}
	return answer.C("comment", "list", append(pairs, "from", itoa(from))...)
}
