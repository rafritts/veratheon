package note

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

const maxEdits = limits.EditsPerCall

var editOp = verb.Op{
	Name:    "edit",
	Summary: "Change a note by replacements: each old text must appear exactly once. All or none, unless partial=true. No version needed.",
	Mutates: true,
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Required: true, Summary: "The note to change."},
		{Name: "edits", Type: verb.List, Required: true, Summary: `Replacements applied in order, sent as an array: [{"old": "exact current text", "new": "what replaces it"}], at most 50.`, Example: `[{"old": "Ship on Friday.", "new": "Ship on Monday."}]`},
		{Name: "partial", Type: verb.Boolean, Summary: "Apply the edits that match and report the rest, instead of all or none."},
		declareArg,
	},
	Build: buildEdit,
}

type replacement struct{ Old, New string }

func buildEdit(args verb.Args) (verb.Work, error) {
	path, err := args.Need("path")
	if err != nil {
		return verb.Work{}, err
	}
	if path, err = itempath.Clean("path", path); err != nil {
		return verb.Work{}, err
	}
	edits, err := editsArg(args)
	if err != nil {
		return verb.Work{}, err
	}
	partial, err := args.Bool("partial")
	if err != nil {
		return verb.Work{}, err
	}
	declare, err := declareFrom(args)
	if err != nil {
		return verb.Work{}, err
	}
	pairs := []string{"path", path, "edits", "…"}
	if partial {
		pairs = append(pairs, "partial", "true")
	}
	again := retry{op: "edit", pairs: pairs, argFor: map[string]string{rules.FixBody: "edits"}}
	return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runEdit(ctx, tx, path, edits, partial, declare, again)
	}}, nil
}

// editsArg accepts the list as sent, or as a JSON string of the list,
// which some platforms send instead.
func editsArg(args verb.Args) ([]replacement, error) {
	raw := args["edits"]
	if s, ok := raw.(string); ok {
		var list []any
		if err := json.Unmarshal([]byte(s), &list); err != nil {
			return nil, obs.E(obs.BadRequest, `argument edits must be a list of {"old", "new"}`, nil)
		}
		raw = list
	}
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil, obs.E(obs.BadRequest, `argument edits is required: a list of {"old", "new"}`, nil)
	}
	if len(list) > maxEdits {
		return nil, obs.Ef(obs.BadRequest, nil, "argument edits may hold at most %d replacements", maxEdits)
	}
	out := make([]replacement, 0, len(list))
	for i, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, obs.Ef(obs.BadRequest, nil, `argument edits: item %d is not {"old", "new"}`, i+1)
		}
		o, ok1 := m["old"].(string)
		n, ok2 := m["new"].(string)
		if !ok1 || !ok2 || o == "" {
			return nil, obs.Ef(obs.BadRequest, nil, `argument edits: item %d needs a non-empty "old" and a "new" string`, i+1)
		}
		if err := refuseWrapper("edits", n); err != nil {
			return nil, err
		}
		out = append(out, replacement{o, n})
	}
	return out, nil
}

// miss is an edit that did not apply.
type miss struct {
	n       int   // 1-based position in the stack
	matches []int // line numbers where old was found, when more than once
	near    []int // line numbers closest to old, when not found
	nearTxt []string
	why     string // one line
}

func runEdit(ctx context.Context, tx *workspace.Tx, path string, edits []replacement, partial bool, declare string, again retry) (answer.Answer, error) {
	s, err := newSession(ctx, tx, declare, again)
	if err != nil {
		return answer.Answer{}, err
	}
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Write, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	cur, found, err := load(ctx, tx, path)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return noSuchNote(ctx, tx, s.gate, path, func(c string) answer.Call { return answer.C("note", "read", "path", c) })
	}

	text := cur.Body
	var misses []miss
	applied := 0
	for i, e := range edits {
		switch n := strings.Count(text, e.Old); n {
		case 1:
			text = strings.Replace(text, e.Old, e.New, 1)
			applied++
		case 0:
			misses = append(misses, notFoundMiss(i+1, text, e.Old))
		default:
			misses = append(misses, miss{n: i + 1, matches: matchLines(text, e.Old),
				why: fmt.Sprintf("old text appears %d times; it must appear exactly once", n)})
		}
	}
	if len(misses) > 0 && (!partial || applied == 0) {
		return editRefused(cur.Path, len(edits), misses, partial), nil
	}
	if len(text) > maxBody {
		return answer.Answer{}, obs.Ef(obs.TooLarge, nil, "the edit would make the note longer than %s", answer.Size(maxBody))
	}
	next := cur
	next.Body = text
	prefix := fmt.Sprintf("%d of %d replacements applied · ", applied, len(edits))
	a, err := s.saveVersion(ctx, "edit", store.EventEdit, cur, next, prefix, nil)
	if err != nil || len(misses) == 0 || a.Refused() {
		return a, err
	}
	a.Body = joinLines(a.Body, "not applied:\n"+missLines(misses))
	return a, nil
}

func notFoundMiss(n int, text, old string) miss {
	m := miss{n: n, why: "old text is not in the note"}
	if squash(text) != "" && strings.Contains(squash(text), squash(old)) {
		m.why = "old text is not in the note as written; it matches if spaces and line breaks are ignored"
	}
	lines := markdown.Lines(text)
	m.near = nearestLines(lines, firstNonBlank(old), 2)
	for _, l := range m.near {
		m.nearTxt = append(m.nearTxt, lines[l-1])
	}
	return m
}

func editRefused(path string, total int, misses []miss, partial bool) answer.Answer {
	why := fmt.Sprintf("%d of %d edits did not apply, so nothing was changed.", len(misses), total)
	if partial {
		why = "None of the edits applied, so nothing was changed."
	}
	// The fix re-reads the passage the first failed edit was aiming at.
	fix := answer.C("note", "read", "path", path)
	if lines := append(misses[0].matches, misses[0].near...); len(lines) > 0 {
		from, to := lines[0], lines[0]
		for _, l := range lines {
			from, to = min(from, l), max(to, l)
		}
		fix = answer.C("note", "read", "path", path, "lines", lineRange(max(1, from-3), to+3))
	}
	return answer.Answer{
		Refusal: &answer.Refusal{Code: obs.Conflict, Why: why, Fix: &fix},
		Body:    missLines(misses),
		Next:    []answer.Call{answer.C("note", "status", "path", path), answer.LookAt(itempath.FolderOf(path))},
	}
}

func missLines(misses []miss) string {
	var b strings.Builder
	for _, m := range misses {
		fmt.Fprintf(&b, "edit %d: %s", m.n, m.why)
		switch {
		case len(m.matches) > 0:
			b.WriteString("; found at lines " + joinInts(m.matches, 8) + ". Include more of the surrounding text so it matches once.")
		case len(m.near) > 0:
			b.WriteString("; the closest current text:")
			for i, l := range m.near {
				fmt.Fprintf(&b, "\n    line %d | %s", l, answer.Clip(m.nearTxt[i], 120))
			}
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

// matchLines is the line number of each place old starts in text.
func matchLines(text, old string) []int {
	var out []int
	off := 0
	for {
		i := strings.Index(text[off:], old)
		if i < 0 {
			return out
		}
		out = append(out, strings.Count(text[:off+i], "\n")+1)
		off += i + max(1, len(old))
		if off > len(text) {
			return out
		}
	}
}

func joinInts(xs []int, limit int) string {
	var parts []string
	for i, x := range xs {
		if i == limit {
			parts = append(parts, fmt.Sprintf("and %d more", len(xs)-limit))
			break
		}
		parts = append(parts, itoa(x))
	}
	return strings.Join(parts, ", ")
}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

func firstNonBlank(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			return l
		}
	}
	return s
}
