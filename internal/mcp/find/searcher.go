package find

import (
	"context"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/desk"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// searcher holds what one search needs to place, filter and show hits.
type searcher struct {
	tx      *workspace.Tx
	r       request
	people  *roster.People
	gate    *grantcheck.Gate
	areas   map[string]store.Area // every area, archived ones too
	authors map[string]bool       // principal ids author= names; nil for any
	threads map[string]store.Thread
	opened  map[string]bool // thread readability, by thread id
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
	// leftOut is how many comments and desk requests a listing by author
	// left out.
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
	s := &searcher{tx: tx, r: r, people: people, gate: grantcheck.NewGate(tx), areas: map[string]store.Area{},
		threads: map[string]store.Thread{}, opened: map[string]bool{}, tables: map[string]store.SearchEntry{}, forms: map[string][]string{}}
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

// visitor says whether the caller reads a public workspace from outside:
// it sees no comments, desk requests or groups.
func (s *searcher) visitor() bool { return s.tx.Caller.Kind == store.KindVisitor }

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

// access says whether the caller may read an item; counted says, when it
// may not, whether the item is a match to count as hidden (one a Grant
// would open) rather than one that is simply someone else's.
func (s *searcher) access(ctx context.Context, e store.SearchEntry, area string) (ok, counted bool, err error) {
	if s.visitor() {
		// A visitor of a public workspace reads all of its content, as the
		// website's read routes serve it, and none of the team's own talk:
		// comments, desk requests, groups.
		if teamOnly(e.Kind) {
			return false, false, nil
		}
		return true, false, nil
	}
	switch e.Kind {
	case kindNote, kindDoc:
		ok, err := s.gate.Readable(e.Name)
		return ok, !ok, err
	case kindTable:
		ok := s.tx.May(grants.Read, grants.Table(e.Name))
		return ok, !ok, nil
	case kindPointer:
		a, found := s.areas[area]
		ok := found && s.tx.May(grants.Read, grants.Folder(a.Folder))
		return ok, !ok, nil
	case kindBot:
		return true, false, nil
	case kindGroup:
		return true, false, nil
	case kindComment:
		if v, seen := s.opened[e.Scope]; seen {
			return v, !v, nil
		}
		t, found := s.thread(ctx, e.Scope)
		v := found && comment.ThreadReadable(s.tx, t)
		s.opened[e.Scope] = v
		return v, found && !v, nil
	case kindIssue:
		ok := s.tx.May(grants.Read, grants.Folder(store.FolderIssue))
		return ok, !ok, nil
	case kindItem:
		ok := s.tx.May(grants.Read, grants.Folder(store.FolderQueue+e.Scope+"/"))
		return ok, !ok, nil
	case kindDesk:
		// A desk request is its filer's, and the librarian's to resolve;
		// another's is not hidden from the caller by a Grant, so it is not
		// counted either.
		return e.Scope == s.tx.Caller.ID || desk.Resolves(s.tx.Caller.Rank), false, nil
	}
	return false, false, nil
}

// tableReadable says whether the caller may read a table's rows.
func (s *searcher) tableReadable(name string) bool {
	return s.visitor() || s.tx.May(grants.Read, grants.Table(name))
}
