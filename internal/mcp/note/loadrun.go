package note

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/upload"
	"github.com/rafritts/veratheon-tyrant/internal/membudget"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// staged is one note of a load, stored and checked, waiting for the
// load's verdict.
type staged struct {
	item  loadItem
	saved store.Note
	p     proposal
	v     verdict
}

// loadMemoryWait is how long a note load waits for memory to come free.
const loadMemoryWait = 5 * time.Second

// loadHeldBytes is what a note load of a file of size bytes holds.
func loadHeldBytes(size int64) int64 { return 2*size + 4<<20 }

// runLoad reads the file, stores every note that can be stored, checks
// them all as a write would, and then keeps the load or refuses it whole.
// A refusal is rolled back by the workspace's savepoint, so the notes
// stored to check them go with it; a dry run is rolled back the same way.
func runLoad(ctx context.Context, tx *workspace.Tx, files blobs.Store, l loadArgs) (answer.Answer, error) {
	if tx.RequestID == "" && !tx.DryRun {
		return noRequestID(l), nil
	}
	s, err := newSession(ctx, tx, l.declare, l.again(tx))
	if err != nil {
		return answer.Answer{}, err
	}
	rc, size, ref, err := upload.Open(ctx, files, tx.WorkspaceID, l.file, l.begin())
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	defer rc.Close()
	// Every note of the file is held while the load is checked: about 1.3
	// times the file's size, measured (a 49 MB file of 2,000 notes held 61
	// MiB), taken from the machine's memory budget first.
	give, err := membudget.Machine.Take(ctx, loadHeldBytes(size), loadMemoryWait, "note load")
	if err != nil {
		return answer.Answer{}, err
	}
	defer give()
	start := time.Now()
	items, bad, over, err := readLoad(rc, l.into)
	if err != nil {
		return answer.Answer{}, err
	}
	if over {
		fix := l.begin()
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.TooLarge, Fix: &fix, Why: fmt.Sprintf(
			"The file holds more than %d notes, the most one load files. Nothing was filed. Split it into files of at most %d lines and load each.",
			limits.LoadNotes, limits.LoadNotes)}}, nil
	}
	r := &loadReport{bad: bad, read: len(items) + len(bad), counts: map[string]int{}}
	ok, err := s.screen(ctx, items, r)
	if err != nil {
		return answer.Answer{}, err
	}
	late := func() bool { return time.Since(start) > loadLimit }
	var all []*staged
	for _, it := range ok {
		if late() {
			return loadTimeout(l, it.line), nil
		}
		saved, err := store.CreateNote(ctx, tx.Conn, store.Note{Path: it.path, Title: it.title, Body: it.body, Author: tx.Caller.ID, Why: tx.Why}, tx.Now)
		if err != nil {
			return answer.Answer{}, err
		}
		all = append(all, &staged{item: it, saved: saved})
	}
	// Every note is stored before any is checked, so references between
	// notes of this load resolve.
	for _, st := range all {
		if late() {
			return loadTimeout(l, st.item.line), nil
		}
		if st.p, err = s.propose(ctx, st.saved, st.item.sources); err != nil {
			return answer.Answer{}, err
		}
		if st.v, err = s.check(ctx, st.p); err != nil {
			return answer.Answer{}, err
		}
		if err := r.noteRefs(ctx, tx, st); err != nil {
			return answer.Answer{}, err
		}
		r.checked += len(st.v.results)
		for _, res := range rules.BrokenOnes(st.v.results) {
			r.rule(res, st.item)
		}
	}
	if r.blocked(l.declare) {
		return r.refusal(s, l), nil
	}
	ids := make([]int64, 0, len(all))
	sources := 0
	for _, st := range all {
		if err := st.v.record(ctx, s, "load", st.saved); err != nil {
			return answer.Answer{}, err
		}
		if err := s.recordConvention(ctx, nil, st.saved); err != nil {
			return answer.Answer{}, err
		}
		var c change
		if err := s.keep(ctx, &c, st.p, st.saved); err != nil {
			return answer.Answer{}, err
		}
		sources += c.added
		ids = append(ids, st.saved.ID)
		r.bytes += len(st.saved.Body)
		r.lines += len(markdown.Lines(st.saved.Body))
	}
	r.sources = sources
	id, err := store.InsertNoteLoad(ctx, tx.Conn, store.NoteLoad{PrincipalID: tx.Caller.ID, At: tx.Now, RequestID: tx.RequestID,
		Why: tx.Why, File: l.file}, ids)
	if err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsChanged: int64(len(ids)), Bytes: int64(r.bytes)})
	return r.answer(ctx, s, l, id)
}

// screen sorts out the lines that cannot be filed whatever the Rules say:
// a path sent twice, a path the caller may not write, a path where a note
// already is. It also counts the notes per folder and area.
func (s *session) screen(ctx context.Context, items []loadItem, r *loadReport) ([]loadItem, error) {
	seen := map[string]int{}
	var ok []loadItem
	for _, it := range items {
		folder := itempath.FolderOf(it.path)
		if _, counted := r.counts[folder]; !counted {
			r.folders = append(r.folders, folder)
		}
		r.counts[folder]++
		if first, dup := seen[it.path]; dup {
			r.dups = append(r.dups, fmt.Sprintf("lines %d and %d: %s", first, it.line, it.path))
			continue
		}
		seen[it.path] = it.line
		ref, err := grantcheck.Allow(ctx, s.tx, s.people, grants.Write, grants.Item(it.path))
		if err != nil {
			return nil, err
		}
		if ref != nil {
			if r.grant == nil {
				r.grant = ref
			}
			r.noGrant = append(r.noGrant, fmt.Sprintf("line %d: %s", it.line, it.path))
			continue
		}
		cur, exists, err := load(ctx, s.tx, it.path)
		if err != nil {
			return nil, err
		}
		if exists {
			r.clashes = append(r.clashes, fmt.Sprintf("line %d: %s (version %d, by %s)", it.line, it.path, cur.Version, s.people.Who(s.tx, cur.Author)))
			continue
		}
		ok = append(ok, it)
	}
	sort.Strings(r.folders)
	areas := map[string]bool{}
	for _, f := range r.folders {
		pl, err := locate.Path(ctx, s.tx, s.people, f)
		if err != nil {
			return nil, err
		}
		name := pl.Area
		if name == "" {
			name = "(no area)"
		}
		if !areas[name] {
			areas[name] = true
			r.areas = append(r.areas, name)
		}
		if r.byArea == nil {
			r.byArea = map[string]int{}
		}
		r.byArea[name] += r.counts[f]
		if len(r.areas) == 1 {
			r.custodian = pl.Custodian
		}
	}
	return ok, nil
}

// noteRefs adds the references of one staged note that do not resolve:
// a name nothing has, or a row the loader cannot see now, checked under
// its own Grants as a write checks it.
func (r *loadReport) noteRefs(ctx context.Context, tx *workspace.Tx, st *staged) error {
	for _, t := range st.p.found {
		if t.What == refs.Missing && refs.Placeholder(t.Ref.String()) {
			continue // template text such as #id, as a write leaves it unreported
		}
		r.refs++
		switch {
		case t.What == refs.Missing:
			s := fmt.Sprintf("line %d: %s", st.item.line, t.Ref.String())
			if len(t.Nearest) > 0 {
				s += " (nearest " + t.Nearest[0] + ")"
			} else if h := t.Hint(); h != "" {
				s += " (" + h + ")"
			}
			r.unresolved = append(r.unresolved, s)
		case t.What == refs.Row:
			there, err := grantcheck.RowVisible(ctx, tx, t.Table, t.RowID)
			if err != nil {
				return err
			}
			if !there {
				r.unresolved = append(r.unresolved, fmt.Sprintf("line %d: %s (no row there that you can read now)", st.item.line, t.Ref.String()))
			}
		}
	}
	r.skipped += st.p.skipped
	return nil
}

func loadTimeout(l loadArgs, line int) answer.Answer {
	fix := l.begin()
	return answer.Answer{Refusal: &answer.Refusal{Code: obs.Timeout, Fix: &fix, Why: fmt.Sprintf(
		"The load ran past its time limit of %s at line %d and was stopped. Nothing was filed. Split the file and load it in parts.", loadLimit, line)}}
}
