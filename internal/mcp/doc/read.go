package doc

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var readOp = verb.Op{
	Name: "read",
	Summary: "Read a doc as text: its description and the text extracted from it. A long text comes as its outline (headings or pages) and the first part. " +
		"The text comes between two ═══ lines, which are not part of it.",
	Args: []verb.Arg{
		pathArg,
		{Name: "version", Type: verb.Integer, Summary: "A past version."},
		{Name: "lines", Type: verb.String, Summary: "Lines of the text: 21-34, 21 or 21-."},
	},
	Build: buildRead,
}

type readArgs struct {
	path     string
	version  int
	from, to int // to 0: to the end
	ranged   bool
}

func buildRead(args verb.Args) (verb.Work, error) {
	var r readArgs
	var err error
	if r.path, err = needPath(args); err != nil {
		return verb.Work{}, err
	}
	if r.version, err = args.Int("version", 0); err != nil {
		return verb.Work{}, err
	}
	if r.version < 0 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument version must be 1 or more", nil)
	}
	lines, err := args.String("lines")
	if err != nil {
		return verb.Work{}, err
	}
	if strings.TrimSpace(lines) != "" {
		var ok bool
		if r.from, r.to, ok = parseLines(lines); !ok {
			return verb.Work{}, obs.E(obs.BadRequest, "argument lines must look like 21-34, 21 or 21-", nil)
		}
		r.ranged = true
	}
	return verb.Work{Target: r.path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runRead(ctx, tx, r)
	}}, nil
}

func runRead(ctx context.Context, tx *workspace.Tx, r readArgs) (answer.Answer, error) {
	s, err := newSession(ctx, tx, "", retry{})
	if err != nil {
		return answer.Answer{}, err
	}
	if ref, err := grantcheck.Allow(ctx, tx, s.people, grants.Read, grants.Item(r.path)); err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	cur, found, err := load(ctx, tx, r.path)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return noSuchDoc(ctx, s, r.path, func(c string) answer.Call { return answer.C("doc", "read", "path", c) })
	}
	d := cur
	past := r.version > 0 && r.version != cur.Version
	if past {
		if r.version > cur.Version {
			return badVersion(cur.Path, r.version, cur.Version), nil
		}
		if d, err = store.DocVersion(ctx, tx.Conn, cur.ID, r.version); err != nil {
			return answer.Answer{}, err
		}
	}

	var b strings.Builder
	b.WriteString(s.header(cur, d))
	if d.Description != "" {
		b.WriteString("\ndescription: " + answer.Clip(d.Description, 600))
	} else {
		b.WriteString("\ndescription: none given")
	}
	b.WriteString("\ntext: " + textFinding(d))
	lines := markdown.Lines(d.Text)
	end, to := 0, len(lines)
	if d.HasText {
		from := 1
		if r.ranged {
			from = r.from
			if r.to > 0 {
				to = min(r.to, len(lines))
			}
			if from > len(lines) {
				fix := answer.C("doc", "read", "path", d.Path)
				return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
					Why: fmt.Sprintf("The text of %s has %s, so lines %s do not exist.", d.Path, answer.Lines(len(lines)), r.rangeText())}}, nil
			}
		}
		var text string
		var cut bool
		end, text, cut = window(lines, from, to)
		if !(!r.ranged && end == len(lines) && !cut) {
			if ol := outline(d.Text, lines); ol != "" && !(r.ranged && len(lines) <= limits.ReadLines) {
				b.WriteString("\noutline:\n" + ol)
			}
			fmt.Fprintf(&b, "\nshowing lines %d–%d of %d", from, end, len(lines))
			if cut {
				fmt.Fprintf(&b, " (line %d is longer than one read carries; its first %s are shown)", end, answer.Size(limits.ReadBytes))
			}
		}
		b.WriteString("\n\n" + answer.Fence("doc", text))
		tx.Count(obs.Counts{RowsReturned: 1, Bytes: int64(len(text))})
	} else {
		tx.Count(obs.Counts{RowsReturned: 1})
	}

	pl, err := locate.Path(ctx, tx, s.people, d.Path)
	if err != nil {
		return answer.Answer{}, err
	}
	recent, err := s.recent(ctx, cur)
	if err != nil {
		return answer.Answer{}, err
	}
	a := answer.Answer{Body: b.String(), Where: pl.String(), Recent: recent}
	if d.HasText && end < to {
		args := []string{"path", d.Path, "lines", lineRange(end+1, min(to, end+limits.ReadLines))}
		if past {
			args = append(args, "version", itoa(d.Version))
		}
		a.Next = append(a.Next, answer.C("doc", "read", args...))
	}
	fetch := answer.C("doc", "fetch", "path", d.Path)
	if past {
		fetch.Args = append(fetch.Args, answer.Arg{Name: "version", Value: itoa(d.Version)})
	}
	a.Next = append(a.Next, fetch)
	writable := tx.May(grants.Write, grants.Item(d.Path))
	switch {
	case past && writable:
		a.Next = append(a.Next, answer.C("doc", "restore", "path", d.Path, "version", itoa(d.Version)))
	case writable:
		a.Next = append(a.Next, answer.C("doc", "revise", "path", d.Path, "based_on", itoa(cur.Version), "bytes", "…"))
		if d.Description == "" {
			a.Next = append(a.Next, answer.C("doc", "describe", "path", d.Path, "description", "…"))
		}
	}
	a.Next = append(a.Next, answer.C("doc", "history", "path", d.Path))
	return a, nil
}

// header is the line a read leads with: version, kind, size, who changed it.
func (s *session) header(cur, d store.Doc) string {
	kind := typeWords(d.Type) + ", " + answer.Size(int(d.Size))
	if d.Version != cur.Version {
		return fmt.Sprintf("doc %s · version %d, not current (current is %d) · %s · made by %s %s",
			d.Path, d.Version, cur.Version, kind, s.who(d.Author), s.ago(d.CreatedAt))
	}
	return fmt.Sprintf("doc %s · version %d · %s · changed by %s %s", d.Path, d.Version, kind, s.who(d.Author), s.ago(d.UpdatedAt))
}

func (r readArgs) rangeText() string { return lineRange(r.from, max(r.from, r.to)) }
