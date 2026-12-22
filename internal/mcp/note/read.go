package note

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/refcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var readOp = verb.Op{
	Name: "read",
	Summary: "Read a note, a past version of it, or a range of its lines. A long note comes as its outline and the first part. " +
		"The text comes between two ═══ lines, which are not part of it: send only what is between them back in a write.",
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Required: true, Summary: "The note to read."},
		{Name: "version", Type: verb.Integer, Summary: "A past version. Leave it out for the current one."},
		{Name: "lines", Type: verb.String, Summary: "A range of lines: 21-34, 21, or 21- for the rest."},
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
	path, err := args.Need("path")
	if err != nil {
		return verb.Work{}, err
	}
	if r.path, err = itempath.Clean("path", path); err != nil {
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
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	gate := grantcheck.NewGate(tx)
	if ref, err := grantcheck.Allow(ctx, tx, people, grants.Read, grants.Item(r.path)); err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	cur, found, err := load(ctx, tx, r.path)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return noSuchNote(ctx, tx, gate, r.path, func(c string) answer.Call { return answer.C("note", "read", "path", c) })
	}
	n := cur
	past := r.version > 0 && r.version != cur.Version
	if past {
		if r.version > cur.Version {
			return badVersion(cur.Path, r.version, cur.Version), nil
		}
		if n, err = store.NoteVersion(ctx, tx.Conn, cur.ID, r.version); err != nil {
			return answer.Answer{}, err
		}
	}
	lines := markdown.Lines(n.Body)
	from, to := 1, len(lines)
	if r.ranged {
		from = r.from
		if r.to > 0 {
			to = min(r.to, len(lines))
		}
		if from > len(lines) {
			fix := answer.C("note", "read", "path", n.Path)
			return answer.Answer{Refusal: &answer.Refusal{
				Code: obs.BadRequest,
				Why:  fmt.Sprintf("Note %s has %s, so lines %s do not exist.", n.Path, answer.Lines(len(lines)), lineRange(r.from, max(r.from, r.to))),
				Fix:  &fix,
			}}, nil
		}
	}
	end, text, cut := window(lines, from, to)
	whole := !r.ranged && from == 1 && end == len(lines) && !cut

	var b strings.Builder
	b.WriteString(header(tx, people, cur, n, len(lines)))
	if n.Title != "" {
		b.WriteString("\ntitle: " + answer.Clip(n.Title, 200))
	}
	found2, skipped, err := refcheck.References(ctx, tx, gate, n.Body)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(found2) > 0 {
		b.WriteString("\nreferences: " + refcheck.RefLine(found2, skipped))
	}
	by, err := store.ReferrersOf(ctx, tx.Conn, cur.Path, "note", cur.ID, cur.ID)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(by) > 0 {
		fmt.Fprintf(&b, "\nreferred to by: %s · look at=%s shows which", answer.Count(len(by), "other note"), cur.Path)
	}
	if !whole {
		if hs := markdown.Outline(n.Body); len(hs) > 0 && !(r.ranged && len(lines) <= limits.ReadLines) {
			b.WriteString("\noutline:\n" + strings.Join(markdown.RenderOutline(hs, "  "), "\n"))
		}
		fmt.Fprintf(&b, "\nshowing lines %d–%d of %d", from, end, len(lines))
		if cut {
			fmt.Fprintf(&b, " (line %d is longer than one read carries; its first %s are shown)", end, answer.Size(limits.ReadBytes))
		}
	}
	if len(lines) == 0 {
		b.WriteString("\n(the note is empty)")
	} else {
		b.WriteString("\n\n" + answer.Fence("note", text))
	}
	tx.Count(obs.Counts{RowsReturned: 1, Bytes: int64(len(text))})

	pl, err := locate.Path(ctx, tx, people, n.Path)
	if err != nil {
		return answer.Answer{}, err
	}
	recent, err := Recent(ctx, tx, people, cur.ID, cur.Version)
	if err != nil {
		return answer.Answer{}, err
	}
	a := answer.Answer{Body: b.String(), Where: pl.String(), Recent: recent}
	if end < to {
		args := []string{"path", n.Path, "lines", lineRange(end+1, min(to, end+limits.ReadLines))}
		if past {
			args = append(args, "version", itoa(n.Version))
		}
		a.Next = append(a.Next, answer.C("note", "read", args...))
	}
	writable := tx.May(grants.Write, grants.Item(n.Path))
	switch {
	case past && writable:
		a.Next = append(a.Next, answer.C("note", "restore", "path", n.Path, "version", itoa(n.Version)))
		a.Next = append(a.Next, answer.C("note", "read", "path", n.Path))
	case past:
		a.Next = append(a.Next, answer.C("note", "read", "path", n.Path))
	case writable:
		a.Next = append(a.Next,
			answer.C("note", "write", "path", n.Path, "mode", "replace", "based_on", itoa(cur.Version), "body", "…"),
			answer.C("note", "write", "path", n.Path, "mode", "append", "body", "…"))
	}
	a.Next = append(a.Next, answer.C("note", "status", "path", n.Path, "since", itoa(cur.Version)))
	return a, nil
}

// header is the line a read leads with: version, size, who changed it.
func header(tx *workspace.Tx, people *roster.People, cur, n store.Note, lines int) string {
	if n.Version != cur.Version {
		return fmt.Sprintf("note %s · version %d, not current (current is %d) · %s, %s · made by %s %s",
			n.Path, n.Version, cur.Version, answer.Lines(lines), answer.Size(len(n.Body)), people.Who(tx, n.Author), answer.Ago(tx.Now, n.CreatedAt))
	}
	return fmt.Sprintf("note %s · version %d · %s, %s · changed by %s %s",
		n.Path, n.Version, answer.Lines(lines), answer.Size(len(n.Body)), people.Who(tx, n.Author), answer.Ago(tx.Now, n.UpdatedAt))
}

// window takes lines from..to (1-based) within the read budget and returns
// the last line taken and the text. cut is set when one line alone is over
// the byte budget and only its start is shown.
func window(lines []string, from, to int) (end int, text string, cut bool) {
	if len(lines) == 0 {
		return 0, "", false
	}
	var b strings.Builder
	end = from - 1
	for i := from; i <= to; i++ {
		l := lines[i-1]
		if i-from >= limits.ReadLines || (end >= from && b.Len()+len(l)+1 > limits.ReadBytes) {
			break
		}
		if b.Len()+len(l) > limits.ReadBytes {
			l, cut = cutBytes(l, limits.ReadBytes), true
		}
		if i > from {
			b.WriteByte('\n')
		}
		b.WriteString(l)
		end = i
		if cut {
			break
		}
	}
	return end, b.String(), cut
}
