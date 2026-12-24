package find

import (
	"context"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/comment"
	"github.com/rafritts/veratheon/internal/mcp/roster"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// searcher holds what one search needs to place, filter and show hits.
type searcher struct {
	tx      *workspace.Tx
	r       request
	people  *roster.People
	areas   map[string]store.Area // every area, archived ones too
	authors map[string]bool       // principal ids author= names; nil for any
	threads map[string]store.Thread
	tables  map[string]store.SearchEntry
	indexed []store.IndexedTable // the tables whose rows the index holds, and those too big for it
	forms   map[string][]string  // a word's forms in the index, by word
	counts  map[string]int       // items in the index, by kind
	// indexSize is how many items the index holds, which a word's rarity
	// is reckoned against; within is the FTS5 expression every hit of the
	// search holds, once narrowed ("" when none).
	indexSize int
	within    string
	// scoped says that the filters judge the common words of the query:
	// they are read in full, and one few items in the filters hold
	// narrows there (see scope.go).
	scoped bool
	// leftOut is how many comments a listing by author left out.
	leftOut int
	// rowsHeld is how many rows the index holds, which a word's rarity
	// among rows is reckoned against.
	rowsHeld int64
	replaced map[string]replacedBy // nil until read
	// synonymsHeld says the synonyms Convention exists.
	synonymsHeld bool
}

func newSearcher(ctx context.Context, tx *workspace.Tx, r request) (*searcher, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return nil, err
	}
	list, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	s := &searcher{tx: tx, r: r, people: people, areas: map[string]store.Area{},
		threads: map[string]store.Thread{}, tables: map[string]store.SearchEntry{}, forms: map[string][]string{}}
	for _, a := range list {
		s.areas[a.Name] = a
	}
	if s.counts, err = store.SearchEntryCounts(ctx, tx.Conn); err != nil {
		return nil, err
	}
	for _, n := range s.counts {
		s.indexSize += n
	}
	tables, err := store.AllSearchEntries(ctx, tx.Conn, kindTable)
	if err != nil {
		return nil, err
	}
	for _, t := range tables {
		s.tables[t.Name] = t
	}
	if s.indexed, err = store.IndexedTables(ctx, tx.Conn); err != nil {
		return nil, err
	}
	for _, t := range s.indexed {
		if t.State == store.RowsIndexed {
			s.rowsHeld += t.Rows
		}
	}
	return s, nil
}

// areaOf is the area an item lies in: a note's or doc's from the deepest
// area folder that holds its path; a table's or pointer's as recorded; a
// comment's from what its thread is on.
func (s *searcher) areaOf(ctx context.Context, e store.SearchEntry) string {
	switch e.Kind {
	case kindNote, kindDoc:
		return s.areaOfPath(e.Name)
	case kindTable, kindPointer, kindIssue, kindItem:
		return e.Area
	case kindComment:
		t, ok := s.thread(ctx, e.Scope)
		if !ok {
			return ""
		}
		switch t.AnchorKind {
		case comment.OnNote, comment.OnDoc, comment.OnFolder:
			return s.areaOfPath(t.Anchor)
		case comment.OnArea:
			return t.Anchor
		case comment.OnTable, comment.OnRow:
			table, _, _ := strings.Cut(t.Anchor, "/")
			return s.tables[table].Area
		}
	}
	return ""
}

func (s *searcher) areaOfPath(path string) string {
	best, area := -1, ""
	for _, a := range s.areas {
		if strings.HasPrefix(path, a.Folder) && len(a.Folder) > best {
			area, best = a.Name, len(a.Folder)
		}
	}
	return area
}

// archived says whether an area is archived: what lies there is kept
// for reference and ranks below current material.
func (s *searcher) archived(area string) bool { return s.areas[area].Archived }

func (s *searcher) thread(ctx context.Context, id string) (store.Thread, bool) {
	if t, ok := s.threads[id]; ok {
		return t, true
	}
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return store.Thread{}, false
	}
	t, err := store.ThreadByID(ctx, s.tx.Conn, n)
	if err != nil {
		return store.Thread{}, false
	}
	s.threads[id] = t
	return t, true
}

// anchorPath is the note, doc or folder a comment's thread is on, "" for
// anything else.
func (s *searcher) anchorPath(ctx context.Context, e store.SearchEntry) (path, table string) {
	t, ok := s.thread(ctx, e.Scope)
	if !ok {
		return "", ""
	}
	switch t.AnchorKind {
	case comment.OnNote, comment.OnDoc, comment.OnFolder:
		return t.Anchor, ""
	case comment.OnTable, comment.OnRow:
		table, _, _ := strings.Cut(t.Anchor, "/")
		return "", table
	}
	return "", ""
}
