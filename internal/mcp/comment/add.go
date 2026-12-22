package comment

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var addOp = verb.Op{
	Name: "add",
	// Comments are the human and their bots talking; support is
	// neither, and its words there would read as one of them.
	NotForSupport: true,
	Summary:       "Start a thread on something, or on the board. @name puts it in front of a bot or group; #path L4-6 points at data.",
	Args: []verb.Arg{
		{Name: "body", Type: verb.String, Required: true, Summary: "Text, with @ and # references; at most 8 KB."},
		{Name: "on", Type: verb.String, Summary: "What it is on; none for the board."},
	},
	Mutates: true,
	Build: func(args verb.Args) (verb.Work, error) {
		on, err := args.String("on")
		if err != nil {
			return verb.Work{}, err
		}
		spec, err := ParseSpec("on", on)
		if err != nil {
			return verb.Work{}, err
		}
		text, err := args.String("body")
		if err != nil {
			return verb.Work{}, err
		}
		if text, err = bodyArg(text, true); err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "comments", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			a, _, err := Add(ctx, tx, NewThread{On: spec, Body: text})
			return a, err
		}}, nil
	},
}

// NewThread is a thread to start.
type NewThread struct {
	On   Spec
	Body string
	// Assign, when set, hands the thread to a bot or group as it opens:
	// "@sales-bot", "cs-reps". The human API uses it; a bot assigns with
	// op=assign.
	Assign string
}

// Add opens a thread as the caller and returns the answer and the new
// thread's id (0 when refused). Anyone who may read a thing may comment on
// it.
func Add(ctx context.Context, tx *workspace.Tx, in NewThread) (answer.Answer, int64, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, 0, err
	}
	gate := grantcheck.NewGate(tx)
	anchor, ref, err := resolveSpec(ctx, tx, people, gate, in.On)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, 0, err
	}
	var checks answer.Checks
	if t, ok := anchor.Target(); ok {
		if ref, err := grantcheck.Allow(ctx, tx, people, readLevel, t); err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, 0, err
		}
		checks.Add("anchor", "you may read it, so you may comment on it")
	} else {
		checks.Add("anchor", anchor.Label+", which anyone may comment on")
	}
	var who assignee
	if in.Assign != "" {
		if who, ref, err = resolveAssignee(ctx, tx, people, in.Assign); err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, 0, err
		}
	}
	b, err := readBody(ctx, tx, gate, in.Body)
	if err != nil {
		return answer.Answer{}, 0, err
	}
	checks.Add("references", b.finding)
	kind := KindOf(tx.Caller)
	row := store.Thread{AnchorKind: anchor.Kind, Anchor: anchor.Name, LineFrom: anchor.From, LineTo: anchor.To,
		Version: anchor.Version, Quoted: anchor.Quoted, AssigneeKind: who.kind, Assignee: who.id}
	id, err := store.OpenThread(ctx, tx.Conn, row, store.Comment{Kind: kind, Author: tx.Caller.ID, Body: in.Body,
		Refs: b.refs, Mentions: b.mentions, CreatedAt: tx.Now})
	if err != nil {
		return answer.Answer{}, 0, err
	}

	changed := fmt.Sprintf("thread %s opened: %q", Ref(id), answer.Clip(firstLine(in.Body), 80))
	if names := mentionNames(people, b.mentions); names != "" {
		changed += " · names " + names
	}
	if who.kind != "" {
		changed += " · assigned to " + who.label
	}
	where, err := whereOf(ctx, tx, people, anchor)
	if err != nil {
		return answer.Answer{}, 0, err
	}
	st := &answer.Status{
		Did:     fmt.Sprintf("comment add  %s  (%s, open)", Ref(id), kind),
		Where:   where,
		Changed: changed,
		Checked: checks,
		NoUndo:  "a comment stays in the thread; when it is settled, comment op=done closes the thread",
	}
	lead := "Posted. Veratheon sends it to no one: the human sees it on the website's comments board, and a bot sees it when it lists comments " +
		"(for=me when it is named with @ or assigned) or reads its briefing."
	a := answer.Answer{Status: st, Body: lead, Next: []answer.Call{answer.C("comment", "list", "on", filterArg(anchor))}}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."
	}
	return a, id, nil
}

// whereOf is the status block's where: line for a thread's anchor.
func whereOf(ctx context.Context, tx *workspace.Tx, people *roster.People, a Anchor) (string, error) {
	s := "on " + a.Label
	if a.Version > 0 {
		s += fmt.Sprintf(" (anchored at version %d)", a.Version)
	}
	if p := a.Path(); p != "" {
		pl, err := locate.Path(ctx, tx, people, p)
		if err != nil {
			return "", err
		}
		s += " · " + pl.String()
	}
	return s, nil
}

// filterArg is the on= value that lists the threads on an anchor's thing.
func filterArg(a Anchor) string {
	switch a.Kind {
	case OnBoard:
		return "board"
	case OnNote, OnDoc, OnFolder:
		return a.Name
	case OnArea:
		return a.Name
	}
	return strings.Fields(a.Label)[0]
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

// mentionNames turns stored mentions back into @names.
func mentionNames(people *roster.People, m string) string {
	var out []string
	for _, f := range strings.Fields(m) {
		switch {
		case strings.HasPrefix(f, "p:"):
			out = append(out, "@"+people.Name(f[2:]))
		case strings.HasPrefix(f, "g:"):
			out = append(out, "@"+f[2:])
		}
	}
	return strings.Join(out, ", ")
}
