package comment

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// View is one thread as a reader sees it now: the thread, its comments,
// what it is on with that thing fetched fresh, and every reference
// resolved. The bot's comment op=read and the human API both render it.
type View struct {
	Thread   store.Thread
	Comments []store.Comment
	Anchor   Anchor
	Where    string // area and custodian of a path anchor, "" otherwise
	// AnchorIs says what the thread is on, in a few words.
	AnchorIs string
	// Drift is set for an anchor on lines.
	Drift *Drift
	// Lines are the anchored lines as they are now, read fresh, from
	// LinesFrom at version LinesVersion. Empty when there are none to show.
	Lines        []string
	LinesFrom    int
	LinesVersion int
	LinesCut     string
	// WrittenBy is who wrote the version an anchor on lines was made at.
	WrittenBy  string
	AnchorCall *answer.Call
	Refs       []RefView
	MoreRefs   int
	people     *roster.People
}

// Read builds the view of the thread a comment id names, for the caller.
func Read(ctx context.Context, tx *workspace.Tx, id int64) (View, *answer.Refusal, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return View{}, nil, err
	}
	th, ref, err := loadThread(ctx, tx, people, id)
	if err != nil || ref != nil {
		return View{}, ref, err
	}
	v := View{Thread: th.row, Comments: th.comments, Anchor: th.anchor, people: people}
	if v.Where, err = placeOf(ctx, tx, people, th.anchor); err != nil {
		return View{}, nil, err
	}
	b := &budget{lines: maxQuotedLines}
	if err := v.fillAnchor(ctx, tx, b); err != nil {
		return View{}, nil, err
	}
	written, more := threadRefs(th.comments)
	if v.Refs, err = resolveRefs(ctx, tx, people, grantcheck.NewGate(tx), written, b); err != nil {
		return View{}, nil, err
	}
	v.MoreRefs = more
	tx.Count(obs.Counts{RowsReturned: int64(len(th.comments))})
	return v, nil, nil
}

func placeOf(ctx context.Context, tx *workspace.Tx, people *roster.People, a Anchor) (string, error) {
	p := a.Path()
	if p == "" {
		return "", nil
	}
	pl, err := locate.Path(ctx, tx, people, p)
	return pl.String(), err
}

// fillAnchor shows what the thread is on, the lines fetched fresh.
func (v *View) fillAnchor(ctx context.Context, tx *workspace.Tx, b *budget) error {
	a := v.Anchor
	look := func(at string) *answer.Call { return callPtr(answer.C("look", "", "at", at)) }
	switch a.Kind {
	case OnBoard:
		v.AnchorIs = "the board: not about one item"
		return nil
	case OnFolder:
		v.AnchorIs, v.AnchorCall = "folder "+a.Name, look(a.Name)
		return nil
	case OnArea:
		v.AnchorIs, v.AnchorCall = "area "+a.Name, look(a.Name)
		return nil
	case OnPrincipal, OnGroup:
		r, _ := refs.ParseOne(a.Label)
		t, err := (&refs.Resolver{Conn: tx.Conn}).Resolve(ctx, r)
		if err != nil {
			return err
		}
		rv, err := view(ctx, tx, v.people, t, b)
		v.AnchorIs, v.AnchorCall = a.Label+": "+rv.Is, look(a.Label)
		return err
	case OnTable, OnRow:
		r, _ := refs.ParseOne(a.Label)
		t, err := (&refs.Resolver{Conn: tx.Conn}).Resolve(ctx, r)
		if err != nil {
			return err
		}
		rv, err := view(ctx, tx, v.people, t, b)
		v.AnchorIs, v.AnchorCall, v.Lines = rv.Is, rv.Call, rv.Data
		return err
	}
	return v.fillNote(ctx, tx, b)
}

func (v *View) fillNote(ctx context.Context, tx *workspace.Tx, b *budget) error {
	a := v.Anchor
	kind := a.Kind // note or doc: the word and the verb
	info, found, err := readItem(ctx, tx.Conn, kind, a.Name)
	if err != nil {
		return err
	}
	gone := !found
	switch {
	case a.From > 0:
		d, err := driftOf(ctx, tx.Conn, a)
		if err != nil {
			return err
		}
		v.Drift = &d
		v.AnchorIs = linesWords(a.From, a.To) + " of " + kind + " " + a.Name
		if found {
			if v.WrittenBy, err = authorOf(ctx, tx.Conn, kind, info.id, a.Version); err != nil {
				return err
			}
			if v.WrittenBy != "" {
				v.WrittenBy = v.people.Who(tx, v.WrittenBy)
			}
		}
		from, to := d.NowFrom, d.NowTo
		lines := d.Now
		if d.MovedFrom > 0 {
			from, to, lines = d.MovedFrom, d.MovedTo, d.Quoted
		}
		if gone || from == 0 {
			return nil
		}
		v.Lines, v.LinesFrom, v.LinesVersion = clipAll(lines), from, d.Current
		var left int
		if v.Lines, left = b.take(v.Lines); left > 0 {
			v.LinesCut = fmt.Sprintf("%d more lines past this answer's budget", left)
		}
		v.AnchorCall = callPtr(answer.C(kind, "read", "path", a.Name, "lines", strings.TrimPrefix(lineRange(from, to), "L")))
	case gone:
		v.AnchorIs = kind + " " + a.Name + ", which is no longer there (moved or removed)"
	case a.Version > 0:
		v.AnchorIs = fmt.Sprintf("version %d of %s %s (current is %d)", a.Version, kind, a.Name, info.version)
		v.AnchorCall = callPtr(answer.C(kind, "read", "path", a.Name, "version", itoa(a.Version)))
	default:
		size := answer.Lines(len(markdown.Lines(info.text)))
		if kind == OnDoc {
			size = info.summary
		}
		v.AnchorIs = fmt.Sprintf("%s %s, version %d, %s, changed by %s %s", kind, a.Name, info.version, size,
			v.people.Who(tx, info.author), answer.Ago(tx.Now, info.at))
		v.AnchorCall = callPtr(answer.C(kind, "read", "path", a.Name))
	}
	return nil
}

// writable reports whether the caller could change the note a thread is on.
func (v View) writable(tx *workspace.Tx) bool {
	return v.Anchor.Kind == OnNote && tx.May(grants.Write, grants.Item(v.Anchor.Name))
}
