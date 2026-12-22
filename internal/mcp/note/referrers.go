package note

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/refcheck"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// referrers are the other live notes whose current version refers to a
// path with #, from the references stored with each version.
type referrers struct {
	notes    int
	readable []string // paths the caller may read, by path
}

func (s *session) referrersOf(ctx context.Context, path string, self int64) (referrers, error) {
	var out referrers
	list, err := store.ReferrersOf(ctx, s.tx.Conn, path, "note", 0, self)
	if err != nil {
		return out, err
	}
	for _, r := range list {
		out.notes++
		if err := out.add(s, r.Path); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (r *referrers) add(s *session, path string) error {
	ok, err := s.gate.Readable(path)
	if ok {
		r.readable = append(r.readable, path)
	}
	return err
}

// rewriteReferrers keeps references right when a note's path changes: each
// other live note that refers to #from gets a new version with #to,
// attributed to the caller with a why that says so. The rewrite is part of
// the change that moved the note, so it needs no Grant of its own on those
// notes: it changes no meaning, only a name that would otherwise point at
// nothing.
func (s *session) rewriteReferrers(ctx context.Context, from, to string, self int64) (referrers, error) {
	var out referrers
	list, err := store.ReferrersOf(ctx, s.tx.Conn, from, "note", 0, self)
	if err != nil {
		return out, err
	}
	why := fmt.Sprintf("#%s moved to #%s; references rewritten by Veratheon", from, to)
	for _, r := range list {
		cur, err := store.NoteByPath(ctx, s.tx.Conn, r.Path)
		if err != nil {
			return out, err
		}
		body, n := refs.Rewrite(cur.Body, from, to)
		if n == 0 {
			continue
		}
		next := cur
		next.Body, next.Author, next.Event, next.Why = body, s.tx.Caller.ID, store.EventEdit, why
		saved, err := store.UpdateNote(ctx, s.tx.Conn, next, cur.Version, s.tx.Now)
		if err != nil {
			return out, err
		}
		found, _, err := refcheck.References(ctx, s.tx, s.gate, saved.Body)
		if err != nil {
			return out, err
		}
		if err := store.SaveRefs(ctx, s.tx.Conn, storedRefs(saved.ID, saved.Version, found)); err != nil {
			return out, err
		}
		out.notes++
		if err := out.add(s, saved.Path); err != nil {
			return out, err
		}
	}
	return out, nil
}

// finding says which notes referred to the old path and that they were
// rewritten: "2 notes rewritten to #general/b (general/c, general/d)".
func (r referrers) finding(from, to string) string {
	if r.notes == 0 {
		return "no other note refers to #" + from
	}
	return answer.Count(r.notes, "note") + " rewritten to #" + to + r.shown()
}

// gone says which notes refer to a path that now names nothing: "1 note
// refers to #general/a (general/b); it now names nothing".
func (r referrers) gone(path string) string {
	if r.notes == 0 {
		return "no other note refers to #" + path
	}
	refer, it := "refer", "they now name"
	if r.notes == 1 {
		refer, it = "refers", "it now names"
	}
	return fmt.Sprintf("%s %s to #%s%s; %s nothing", answer.Count(r.notes, "note"), refer, path, r.shown(), it)
}

// shown lists the readable referrers, at most three, and counts the rest.
func (r referrers) shown() string {
	var parts []string
	for i, p := range r.readable {
		if i == 3 {
			parts = append(parts, itoa(len(r.readable)-3)+" more")
			break
		}
		parts = append(parts, p)
	}
	if hidden := r.notes - len(r.readable); hidden > 0 {
		parts = append(parts, answer.Count(hidden, "note")+" you hold no Grant to read")
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}
