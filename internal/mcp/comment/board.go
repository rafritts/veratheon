package comment

import (
	"context"
	"database/sql"
	"sort"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/roster"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// Filter narrows the board. The zero value is every open thread.
type Filter struct {
	// For is "me" or "@name": threads that name that principal with @, or
	// are assigned to them.
	For string
	// On narrows to threads on a thing, or on anything under a folder or
	// an area. Nil for every anchor.
	On     *Spec
	OnText string // On as written, to repeat it in a call
	// State is open, done or all; "" is open.
	State string
	// By is human, agent, or @name: who started the thread.
	By   string
	From int
}

// ParseFilter checks a filter's shape; names are looked up when it runs.
func ParseFilter(forArg, on, state, by string, from int) (Filter, error) {
	f := Filter{For: strings.TrimSpace(forArg), State: strings.ToLower(strings.TrimSpace(state)), By: strings.TrimSpace(by), From: from}
	if f.For != "" && f.For != "me" && !strings.HasPrefix(f.For, "@") {
		return Filter{}, obs.E(obs.BadRequest, "argument for must be me or @name", nil)
	}
	switch f.State {
	case "", store.ThreadOpen, store.ThreadDone, "all":
	default:
		return Filter{}, obs.E(obs.BadRequest, "argument state must be open, done or all", nil)
	}
	switch b := strings.ToLower(f.By); {
	case b == "" || b == "human" || b == "agent":
		f.By = b
	case !strings.HasPrefix(b, "@"):
		return Filter{}, obs.E(obs.BadRequest, "argument by must be human, agent or @name", nil)
	}
	if strings.TrimSpace(on) != "" {
		s, err := ParseSpec("on", on)
		if err != nil {
			return Filter{}, err
		}
		f.On, f.OnText = &s, strings.TrimSpace(on)
	}
	if from < 0 {
		return Filter{}, obs.E(obs.BadRequest, "argument from must be 0 or more", nil)
	}
	return f, nil
}

// Item is one thread on the board.
type Item struct {
	Thread   store.Thread
	Comments []store.Comment
	Anchor   Anchor
}

// Board is a page of threads and the number that matched in all.
type Board struct {
	Items []Item
	Total int
}

// Query runs a filter for the caller: open threads oldest first, then done
// ones most recently closed first, from f.From, at most limit.
func Query(ctx context.Context, tx *workspace.Tx, people *roster.People, f Filter, limit int) (Board, *answer.Refusal, error) {
	state := f.State
	if state == "" {
		state = store.ThreadOpen
	}
	if state == "all" {
		state = ""
	}
	var on *Anchor
	areaFolder, areaPrefix := "", ""
	if f.On != nil {
		a, ref, err := resolveSpec(ctx, tx, people, *f.On)
		if err != nil || ref != nil {
			return Board{}, ref, err
		}
		on = &a
		if a.Kind == OnArea {
			ar, err := store.AreaByName(ctx, tx.Conn, a.Name)
			if err != nil {
				return Board{}, nil, err
			}
			areaFolder, areaPrefix = ar.Folder, ar.TablePrefix
		}
	}
	forID, ref := forWhom(tx, people, f.For)
	if ref != nil {
		return Board{}, ref, nil
	}
	byID := ""
	if strings.HasPrefix(f.By, "@") {
		p, ok := people.ByName(f.By[1:])
		if !ok {
			return Board{}, &answer.Refusal{Code: obs.NotFound, Why: "No one is named " + f.By + "."}, nil
		}
		byID = p.ID
	}

	threads, comments, err := store.ThreadsByState(ctx, tx.Conn, state)
	if err != nil {
		return Board{}, nil, err
	}
	var b Board
	var shown []Item
	for _, t := range threads {
		cs := comments[t.ID]
		if len(cs) == 0 {
			continue
		}
		a := FromThread(t, people)
		if on != nil && !within(a, *on, areaFolder, areaPrefix) {
			continue
		}
		if forID != "" && !isFor(t, cs, forID) {
			continue
		}
		switch {
		case f.By == "human" && cs[0].Kind != store.HumanComment,
			f.By == "agent" && cs[0].Kind != store.AgentComment,
			byID != "" && cs[0].Author != byID:
			continue
		}
		shown = append(shown, Item{Thread: t, Comments: cs, Anchor: a})
	}
	sort.SliceStable(shown, func(i, j int) bool {
		ti, tj := shown[i].Thread, shown[j].Thread
		if ti.State != tj.State {
			return ti.State == store.ThreadOpen
		}
		if ti.State == store.ThreadDone {
			return ti.ChangedAt.After(tj.ChangedAt)
		}
		return false
	})
	b.Total = len(shown)
	if f.From < len(shown) {
		shown = shown[f.From:]
	} else {
		shown = nil
	}
	if len(shown) > limit {
		shown = shown[:limit]
	}
	b.Items = shown
	return b, nil, nil
}

// forWhom is the principal id a for= filter means.
func forWhom(tx *workspace.Tx, people *roster.People, f string) (string, *answer.Refusal) {
	switch {
	case f == "":
		return "", nil
	case f == "me":
		return tx.Caller.ID, nil
	}
	p, ok := people.ByName(strings.TrimPrefix(f, "@"))
	if !ok {
		return "", &answer.Refusal{Code: obs.NotFound, Why: "No one is named " + f + "."}
	}
	return p.ID, nil
}

// isFor reports whether a thread waits on a principal: it is assigned to
// them, or a comment by someone else in it names them with @.
func isFor(t store.Thread, cs []store.Comment, id string) bool {
	if assignedTo(t, id) {
		return true
	}
	for _, c := range cs {
		if c.Author != id && mentions(c.Mentions, id) {
			return true
		}
	}
	return false
}

// Waiting counts the open threads waiting on who: the briefing's
// "N comments are waiting for you".
func Waiting(ctx context.Context, conn *sql.Conn, who workspace.Caller) (int, error) {
	threads, comments, err := store.ThreadsByState(ctx, conn, store.ThreadOpen)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, t := range threads {
		if isFor(t, comments[t.ID], who.ID) {
			n++
		}
	}
	return n, nil
}

// OpenOn counts the open threads on a note, any of its lines or versions
// included, for look.
func OpenOn(ctx context.Context, conn *sql.Conn, path string) (int, error) {
	return store.OpenThreadsOn(ctx, conn, OnNote, path)
}

// OpenOnDoc counts the open threads on a doc, any of its lines or
// versions included.
func OpenOnDoc(ctx context.Context, conn *sql.Conn, path string) (int, error) {
	return store.OpenThreadsOn(ctx, conn, OnDoc, path)
}

// ReadRow is one row of a table as "col value · col value", found as a
// #table/key reference names it; found is false when it is not there.
func ReadRow(ctx context.Context, tx *workspace.Tx, table, id string) (string, bool, error) {
	s, err := tableShape(ctx, tx, table)
	if err != nil {
		return "", false, err
	}
	return tableRow(ctx, tx, table, s, id)
}
