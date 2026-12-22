package comment

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// maxShown is the most comments one read shows: the first, and the latest
// after it. maxCommentRunes clips a long one.
const (
	maxShown        = 10
	maxCommentRunes = 2000
)

var readOp = verb.Op{
	Name:    "read",
	Summary: "A thread: what it is on, read now, every comment, and each reference with its data and the call that fetches it.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Required: true, Summary: "c41."},
	},
	Build: func(args verb.Args) (verb.Work, error) {
		id, err := idArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: Ref(id), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			v, ref, err := Read(ctx, tx, id)
			if err != nil || ref != nil {
				return answer.Answer{Refusal: ref}, err
			}
			return answer.Answer{Body: v.Render(tx), Where: v.Where, Next: v.next(tx)}, nil
		}}, nil
	},
}

// Render is the thread as a bot reads it.
func (v View) Render(tx *workspace.Tx) string {
	var b strings.Builder
	t := v.Thread
	first := v.Comments[0]
	head := fmt.Sprintf("── %s · %s · %s · %s", first.Kind, v.Anchor.Label, Ref(t.ID), t.State)
	if a := assigneeLabel(v.people, t); a != "" {
		head += " · assigned " + a
	}
	b.WriteString(head + " ──")
	b.WriteString("\non: " + v.AnchorIs)
	if v.WrittenBy != "" {
		b.WriteString(", written by " + v.WrittenBy)
	}
	if d := v.Drift; d != nil {
		b.WriteString("\n    " + d.Summary(v.Anchor))
		if d.Changed && d.Anchored > 0 {
			fmt.Fprintf(&b, "\n    what it was on (version %d, %s):", d.Anchored, lineRange(v.Anchor.From, v.Anchor.To))
			for _, l := range clipAll(d.Quoted) {
				b.WriteString("\n      | " + l)
			}
		}
	}
	if len(v.Lines) > 0 {
		switch {
		case v.LinesVersion > 0:
			fmt.Fprintf(&b, "\n    now, read from version %d (current), %s:", v.LinesVersion, lineRange(v.LinesFrom, v.LinesFrom+len(v.Lines)-1))
		default:
			b.WriteString("\n    now:")
		}
		for _, l := range v.Lines {
			b.WriteString("\n      | " + l)
		}
		if v.LinesCut != "" {
			b.WriteString("\n      … " + v.LinesCut)
		}
	}
	if v.AnchorCall != nil {
		b.WriteString("\n    call: " + v.AnchorCall.String())
	}

	b.WriteString("\n")
	shown := v.Comments
	skipped := 0
	if len(shown) > maxShown {
		skipped = len(shown) - maxShown
		shown = append([]store.Comment{shown[0]}, shown[len(shown)-maxShown+1:]...)
	}
	for i, c := range shown {
		if i == 1 && skipped > 0 {
			fmt.Fprintf(&b, "\n  … %d earlier replies not shown", skipped)
		}
		fmt.Fprintf(&b, "\n%s  %s, %s%s:", Ref(c.ID), author(tx, v.people, c), answer.Ago(tx.Now, c.CreatedAt), eventWords(c))
		for _, l := range strings.Split(clipRunes(c.Body, maxCommentRunes), "\n") {
			b.WriteString("\n  " + l)
		}
	}

	if len(v.Refs) > 0 {
		b.WriteString("\n\nreferences:")
		for _, r := range v.Refs {
			b.WriteString("\n  " + answer.Pad(r.Ref, 20) + r.Is)
			for _, l := range r.Data {
				b.WriteString("\n      | " + l)
			}
			if r.Cut != "" {
				b.WriteString("\n      … " + r.Cut)
			}
			if r.Call != nil {
				b.WriteString("\n      call: " + r.Call.String())
			}
		}
		if v.MoreRefs > 0 {
			fmt.Fprintf(&b, "\n  and %d more references; look op=resolve ref=… gives the call behind any of them", v.MoreRefs)
		}
	}
	if t.State == store.ThreadOpen {
		fmt.Fprintf(&b, "\n\nWhen you change something for this thread, put %s in why= (why=\"%s: …\"): the answer then offers comment op=done for it.", Ref(t.ID), Ref(t.ID))
	}
	return b.String()
}

func eventWords(c store.Comment) string {
	switch c.Event {
	case store.CommentDone:
		return ", marking it done"
	case store.CommentReopen:
		return ", reopening it"
	}
	return ""
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// next is what makes sense after reading a thread.
func (v View) next(tx *workspace.Tx) []answer.Call {
	id := Ref(v.Thread.ID)
	var out []answer.Call
	if v.Thread.State == store.ThreadOpen {
		if v.writable(tx) && v.Anchor.From > 0 {
			out = append(out, answer.C("note", "edit", "path", v.Anchor.Name, "edits", "…", "why", id+": …"))
		}
		out = append(out, answer.C("comment", "reply", "id", id, "body", "…"))
		out = append(out, answer.C("comment", "done", "id", id, "note", "…"))
		if mayAssign(tx) {
			out = append(out, answer.C("comment", "assign", "id", id, "to", "@…"))
		}
	} else {
		out = append(out, answer.C("comment", "reopen", "id", id, "note", "…"))
	}
	if v.AnchorCall != nil {
		out = append(out, *v.AnchorCall)
	}
	return out
}
