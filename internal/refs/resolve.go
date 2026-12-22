package refs

import (
	"context"
	"database/sql"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// What is the kind of thing a reference turned out to name.
type What int

const (
	Missing   What = iota // names nothing that exists
	Principal             // a bot, a guest or the human
	Group
	Note
	Doc
	Table
	Row   // a row of a table, by its id; whether the row exists is not checked
	Issue // an issue, #issues/14
	Queue // a work queue, #queues/research
	Item  // a queue item, #queues/research/482
)

// IssuePrefix starts every reference to an issue: #issues/14.
const IssuePrefix = "issues/"

// IssueNumber is the number a name gives an issue ("issues/14" is 14), and
// false for any other name.
func IssueNumber(name string) (int64, bool) {
	rest, ok := strings.CutPrefix(name, IssuePrefix)
	if !ok || rest == "" || len(rest) > 12 || rest[0] == '0' {
		return 0, false
	}
	var n int64
	for _, c := range rest {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	return n, true
}

// QueuePrefix starts every reference to a queue or its items.
const QueuePrefix = "queues/"

// QueueName splits a name under queues/: "queues/research" is the queue
// research, "queues/research/482" its item 482. ok is false for any other
// name.
func QueueName(name string) (queue string, item int64, ok bool) {
	rest, found := strings.CutPrefix(name, QueuePrefix)
	if !found || rest == "" {
		return "", 0, false
	}
	queue, num, hasItem := strings.Cut(strings.TrimSuffix(rest, "/"), "/")
	if queue == "" || strings.Trim(queue, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return "", 0, false
	}
	if !hasItem {
		return queue, 0, true
	}
	n, isNum := IssueNumber(IssuePrefix + num)
	if !isNum {
		return "", 0, false
	}
	return queue, n, true
}

// Target is a reference resolved against the file.
type Target struct {
	Ref       Ref
	What      What
	Principal store.Principal
	Group     store.Group
	Note      store.NoteInfo
	Doc       store.Doc // without its text
	Table     string
	RowID     string
	Issue     store.Issue // without its text's history
	Queue     store.Queue
	Item      store.QueueItem
	// Handle is set when the reference is a handle: a name a bot gave to
	// a note or doc, lines or a version of it, a table or a row. What and the
	// fields above are then what the handle names now, and Named is the
	// reference it stands for, written with the note's current path.
	Handle *store.Handle
	Named  Ref
	// Nearest are existing names close to a reference that names nothing,
	// written as references: "#finance/q4-summary".
	Nearest []string
}

// Resolver resolves references against one file. It loads what it needs
// once, so resolving every reference in a note costs a few queries.
type Resolver struct {
	Conn *sql.Conn
	// Readable says whether the caller may read a note path. Only readable
	// paths are offered as nearest matches, so a near-miss never shows a
	// name the caller could not have listed. Nil offers every path.
	Readable func(path string) (bool, error)
	// Sees says whether the caller may see what a reference written as
	// "#14 in sales_leads" names: that form links only for a reader who
	// could see it, and is prose to anyone else. Nil sees everything.
	Sees func(Target) (bool, error)

	principals []store.Principal
	groups     []store.Group
	notePaths  []string // notes and docs the caller may read
	loaded     bool
	pathsReady bool
}

// Resolve says what r names.
func (rs *Resolver) Resolve(ctx context.Context, r Ref) (Target, error) {
	t := Target{Ref: r}
	if r.Sigil == '@' {
		return rs.who(ctx, t)
	}
	if r.In > 0 {
		return rs.in(ctx, t)
	}
	// The issues/ folder holds no notes or docs, so a number under it can
	// only be an issue; a missing one has no near names to offer.
	if n, ok := IssueNumber(r.Name); ok && r.From == 0 && r.Version == 0 {
		i, err := store.IssueByID(ctx, rs.Conn, n)
		switch {
		case err == nil:
			t.What, t.Issue = Issue, i
		case obs.CodeOf(err) != obs.NotFound:
			return t, err
		}
		return t, nil
	}
	// queues/ holds no notes or docs either: a name under it is a queue
	// or an item, and nothing else.
	if q, id, ok := QueueName(r.Name); ok && r.From == 0 && r.Version == 0 {
		return rs.queue(ctx, t, q, id)
	}
	n, err := store.NoteInfoByPath(ctx, rs.Conn, r.Name)
	switch {
	case err == nil:
		t.What, t.Note = Note, n
		return t, nil
	case obs.CodeOf(err) != obs.NotFound:
		return t, err
	}
	d, err := store.DocInfoByPath(ctx, rs.Conn, r.Name)
	switch {
	case err == nil:
		t.What, t.Doc = Doc, d
		return t, nil
	case obs.CodeOf(err) != obs.NotFound:
		return t, err
	}
	table, row, _ := strings.Cut(r.Name, "/")
	if !strings.Contains(row, "/") && r.From == 0 && r.Version == 0 {
		ok, err := store.TableExists(ctx, rs.Conn, table)
		if err != nil {
			return t, err
		}
		if ok {
			t.What, t.Table, t.RowID = Table, table, row
			if row != "" {
				t.What = Row
			}
			return t, nil
		}
	}
	if IsHandleName(r.Name) && r.From == 0 && r.Version == 0 {
		h, err := store.HandleByName(ctx, rs.Conn, r.Name)
		switch {
		case err == nil:
			return rs.handle(ctx, t, h)
		case obs.CodeOf(err) != obs.NotFound:
			return t, err
		}
	}
	paths, err := rs.paths(ctx)
	if err != nil {
		return t, err
	}
	for _, p := range Nearest(r.Name, paths, 3) {
		t.Nearest = append(t.Nearest, "#"+p)
	}
	return t, nil
}

func (rs *Resolver) who(ctx context.Context, t Target) (Target, error) {
	if err := rs.load(ctx); err != nil {
		return t, err
	}
	var names []string
	for _, p := range rs.principals {
		if strings.EqualFold(p.Name, t.Ref.Name) {
			t.What, t.Principal = Principal, p
			return t, nil
		}
		names = append(names, p.Name)
	}
	for _, g := range rs.groups {
		if strings.EqualFold(g.Name, t.Ref.Name) {
			t.What, t.Group = Group, g
			return t, nil
		}
		names = append(names, g.Name)
	}
	for _, n := range Nearest(t.Ref.Name, names, 3) {
		t.Nearest = append(t.Nearest, "@"+n)
	}
	return t, nil
}

func (rs *Resolver) load(ctx context.Context) error {
	if rs.loaded {
		return nil
	}
	ps, err := store.Principals(ctx, rs.Conn)
	if err != nil {
		return err
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].Name < ps[j].Name })
	gs, err := store.Groups(ctx, rs.Conn)
	if err != nil {
		return err
	}
	rs.principals, rs.groups, rs.loaded = ps, gs, true
	return nil
}

func (rs *Resolver) paths(ctx context.Context) ([]string, error) {
	if rs.pathsReady {
		return rs.notePaths, nil
	}
	notes, err := store.NoteInfosUnder(ctx, rs.Conn, "")
	if err != nil {
		return nil, err
	}
	docs, err := store.DocsUnder(ctx, rs.Conn, "")
	if err != nil {
		return nil, err
	}
	all := make([]string, 0, len(notes)+len(docs))
	for _, n := range notes {
		all = append(all, n.Path)
	}
	for _, d := range docs {
		all = append(all, d.Path)
	}
	for _, p := range all {
		if rs.Readable != nil {
			ok, err := rs.Readable(p)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
		}
		rs.notePaths = append(rs.notePaths, p)
	}
	rs.pathsReady = true
	return rs.notePaths, nil
}

// Effective is the reference the target is reached by: for a handle, the
// one it stands for; otherwise the reference as written.
func (t Target) Effective() Ref {
	if t.Handle != nil {
		return t.Named
	}
	return t.Ref
}

// Is says in a few words what the target is: "working bot", "group",
// "note", "table", "row of table sales_leads", "handle for note",
// "doc", "nothing".
func (t Target) Is() string {
	s := t.is()
	if t.Handle != nil && t.What != Missing {
		return "handle for " + s
	}
	return s
}

func (t Target) is() string {
	switch t.What {
	case Principal:
		p := t.Principal
		var s string
		switch p.Kind {
		case store.KindGuest:
			s = "guest"
		case store.KindHuman:
			s = "the human"
		case store.KindSupport, store.KindService:
			s = "Veratheon's own, with the human's reach"
		default:
			s = rankWords(p.Rank)
		}
		if p.Evicted {
			s = "evicted " + s
		}
		return s
	case Group:
		return "group"
	case Note:
		return "note"
	case Doc:
		return "doc"
	case Table:
		return "table"
	case Row:
		return "row of table " + t.Table
	case Issue:
		return "issue"
	case Queue:
		return "queue"
	case Item:
		return "item of queue " + t.Item.Queue
	}
	if t.Handle != nil {
		return "nothing: what the handle named is gone"
	}
	return "nothing"
}

func rankWords(r store.Rank) string {
	switch r {
	case store.RankChiefOfStaff:
		return "Chief of Staff"
	case store.RankLibrarian:
		return "librarian"
	}
	return "working bot"
}

// queue resolves a queue, or an item of it. An item named under the wrong
// queue names nothing.
func (rs *Resolver) queue(ctx context.Context, t Target, name string, id int64) (Target, error) {
	if id != 0 {
		it, err := store.QueueItemByID(ctx, rs.Conn, id)
		switch {
		case err == nil && strings.EqualFold(it.Queue, name):
			t.What, t.Item = Item, it
		case err != nil && obs.CodeOf(err) != obs.NotFound:
			return t, err
		}
		return t, nil
	}
	q, err := store.QueueByName(ctx, rs.Conn, name)
	switch {
	case err == nil && q.RemovedAt.IsZero():
		t.What, t.Queue = Queue, q
	case err != nil && obs.CodeOf(err) != obs.NotFound:
		return t, err
	}
	return t, nil
}

// in resolves "#14 in sales_leads": row 14 of the table sales_leads when
// there is one, else item 14 of the queue sales_leads, written then as
// #queues/sales_leads/14; "#3 in issues" is issue 3. What it names must
// exist and be one the caller sees; otherwise it is prose, with no near
// names, as text that only looks like a reference is.
func (rs *Resolver) in(ctx context.Context, t Target) (Target, error) {
	prose := Target{Ref: t.Ref}
	if n, ok := IssueNumber(t.Ref.Name); ok {
		i, err := store.IssueByID(ctx, rs.Conn, n)
		switch {
		case err == nil:
			t.What, t.Issue = Issue, i
		case obs.CodeOf(err) == obs.NotFound:
			return prose, nil
		default:
			return t, err
		}
	} else {
		name, row, _ := strings.Cut(t.Ref.Name, "/")
		ok, err := store.TableExists(ctx, rs.Conn, name)
		if err != nil {
			return t, err
		}
		if ok {
			t.What, t.Table, t.RowID = Row, name, row
		} else {
			q, id, isQueue := QueueName(QueuePrefix + strings.ToLower(name) + "/" + row)
			if !isQueue {
				return prose, nil
			}
			if t, err = rs.queue(ctx, t, q, id); err != nil || t.What == Missing {
				return prose, err
			}
			t.Ref.Name = QueuePrefix + t.Item.Queue + "/" + row
		}
	}
	if rs.Sees != nil {
		ok, err := rs.Sees(t)
		if err != nil || !ok {
			return prose, err
		}
	}
	return t, nil
}

// Prose says the target is text written as "#14 in sales_leads" that
// names nothing the reader sees: not a reference, not reported as one
// that names nothing, and stored nowhere.
func (t Target) Prose() bool { return t.Ref.In > 0 && t.What == Missing }
