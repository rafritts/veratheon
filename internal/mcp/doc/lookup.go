package doc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// load reads the live doc at path; found is false when there is none.
func load(ctx context.Context, tx *workspace.Tx, path string) (store.Doc, bool, error) {
	d, err := store.DocByPath(ctx, tx.Conn, path)
	switch {
	case err == nil:
		return d, true, nil
	case obs.CodeOf(err) == obs.NotFound:
		return store.Doc{}, false, nil
	}
	return store.Doc{}, false, err
}

// loadAny reads the live doc at path or, when there is none, the doc most
// recently removed from it, so its history can still be read and the
// removal undone.
func loadAny(ctx context.Context, tx *workspace.Tx, path string) (store.Doc, bool, error) {
	d, found, err := load(ctx, tx, path)
	if err != nil || found {
		return d, found, err
	}
	d, err = store.RemovedDocByPath(ctx, tx.Conn, path)
	switch {
	case err == nil:
		return d, true, nil
	case obs.CodeOf(err) == obs.NotFound:
		return store.Doc{}, false, nil
	}
	return store.Doc{}, false, err
}

// noSuchDoc is the refusal for a path with no doc: the closest doc paths
// the caller may read, and the call that would work with the first. A note
// at the path is named, since a bot that mixes the two up is common.
func noSuchDoc(ctx context.Context, s *session, path string, fix func(closest string) answer.Call) (answer.Answer, error) {
	r := &answer.Refusal{Code: obs.NotFound, Why: "There is no doc at " + path + "."}
	a := answer.Answer{Refusal: r}
	if _, err := store.NoteInfoByPath(ctx, s.tx.Conn, path); err == nil {
		if ok, err := s.gate.Readable(path); err != nil {
			return answer.Answer{}, err
		} else if ok {
			r.Why = "There is no doc at " + path + "; a note is filed there."
			f := answer.C("note", "read", "path", path)
			r.Fix = &f
			return a, nil
		}
	}
	if now, err := locate.NowAt(ctx, s.tx, s.gate.Readable, "doc", path); err != nil {
		return answer.Answer{}, err
	} else if now != "" {
		r.Why = "There is no doc at " + path + " now; the doc that was there, or was made from it, is at " + now + "."
		f := fix(now)
		r.Fix = &f
		return a, nil
	}
	all, err := store.DocsUnder(ctx, s.tx.Conn, "")
	if err != nil {
		return answer.Answer{}, err
	}
	var paths []string
	for _, d := range all {
		ok, err := s.gate.Readable(d.Path)
		if err != nil {
			return answer.Answer{}, err
		}
		if ok {
			paths = append(paths, d.Path)
		}
	}
	r.Closest = refs.Nearest(path, paths, 3)
	if len(r.Closest) > 0 {
		f := fix(r.Closest[0])
		r.Fix = &f
	}
	a.Next = append(a.Next, answer.FindFor(path), answer.LookAt(itempath.FolderOf(path)))
	return a, nil
}

// badVersion is the refusal for a version the doc never had.
func badVersion(path string, asked, current int) answer.Answer {
	fix := answer.C("doc", "history", "path", path)
	return answer.Answer{Refusal: &answer.Refusal{
		Code: obs.NotFound,
		Why:  fmt.Sprintf("Doc %s has no version %d; it is at version %d.", path, asked, current),
		Fix:  &fix,
	}}
}

// pathTaken refuses a doc at a path where a live note or another live doc
// already is. self is the doc being changed, 0 for a new one.
func (s *session) pathTaken(ctx context.Context, path string, self int64) (*answer.Answer, error) {
	if n, err := store.NoteInfoByPath(ctx, s.tx.Conn, path); err == nil {
		fix := answer.C("note", "status", "path", path)
		return &answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Fix: &fix, Why: fmt.Sprintf(
			"A note is filed at %s (version %d, last changed by %s %s). A doc cannot share its path; choose another.",
			path, n.Version, s.who(n.Author), s.ago(n.UpdatedAt))}}, nil
	} else if obs.CodeOf(err) != obs.NotFound {
		return nil, err
	}
	other, found, err := load(ctx, s.tx, path)
	if err != nil || !found || other.ID == self {
		return nil, err
	}
	r := &answer.Refusal{Code: obs.Conflict, Why: fmt.Sprintf(
		"A doc is already filed at %s (version %d, last changed by %s %s). Nothing was changed. To replace its bytes, revise it with based_on=%d; otherwise choose another path.",
		path, other.Version, s.who(other.Author), s.ago(other.UpdatedAt), other.Version)}
	if s.tx.May(grants.Write, grants.Item(path)) {
		fix := answer.C("doc", "revise", "path", path, "based_on", itoa(other.Version), "bytes", "…")
		r.Fix = &fix
	}
	return &answer.Answer{Refusal: r, Next: []answer.Call{answer.C("doc", "status", "path", path)}}, nil
}

// homePath picks a free name in the caller's home folder for a doc filed
// without a path: from the description when there is one.
func (s *session) homePath(ctx context.Context, description, typ string) (string, *answer.Answer, error) {
	home := s.tx.Caller.HomeFolder()
	if home == "" {
		return "", &answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest,
			Why: "You have no home folder, so a doc you file needs a path."}, Next: []answer.Call{answer.LookAt("")}}, nil
	}
	name := slug(description)
	if name == "" {
		name = "doc-" + s.tx.Now.UTC().Format("2006-01-02")
	}
	ext := extFor(typ)
	for i := 1; i <= 1000; i++ {
		p := home + name + ext
		if i > 1 {
			p = fmt.Sprintf("%s%s-%d%s", home, name, i, ext)
		}
		taken, err := s.pathTaken(ctx, p, 0)
		if err != nil {
			return "", nil, err
		}
		if taken == nil {
			return p, nil, nil
		}
	}
	return "", nil, obs.E(obs.Conflict, "no free doc name in the home folder", nil)
}

// slug makes a name from the first words of a description.
func slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if b.Len() >= 48 {
			break
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
			continue
		}
		dash = true
	}
	return b.String()
}

// recentWindow is how far back recent: looks for someone else's change.
const recentWindow = 5 * time.Minute

// recent is the recent: line for a doc: anyone other than the caller who
// changed it within the last 5 minutes. "" when nobody did.
func (s *session) recent(ctx context.Context, d store.Doc) (string, error) {
	vs, err := store.DocVersions(ctx, s.tx.Conn, d.ID, max(0, d.Version-20), 20)
	if err != nil {
		return "", err
	}
	var latest *store.Doc
	names := map[string]bool{}
	for i := range vs {
		if vs[i].Author == s.tx.Caller.ID || s.tx.Now.Sub(vs[i].CreatedAt) > recentWindow {
			continue
		}
		names[s.people.Name(vs[i].Author)] = true
		latest = &vs[i]
	}
	if latest == nil {
		return "", nil
	}
	if len(names) == 1 {
		return fmt.Sprintf("%s changed this doc %s (version %d)", s.people.Name(latest.Author), s.ago(latest.CreatedAt), latest.Version), nil
	}
	return fmt.Sprintf("%d others changed this doc in the last 5 minutes (latest: version %d by %s, %s)",
		len(names), latest.Version, s.people.Name(latest.Author), s.ago(latest.CreatedAt)), nil
}

// sinceText says who changed a doc after basedOn: "version 3 by sales-bot,
// 2 minutes ago".
func (s *session) sinceText(ctx context.Context, d store.Doc, basedOn int) (string, error) {
	vs, err := store.DocVersions(ctx, s.tx.Conn, d.ID, basedOn, 1000)
	if err != nil || len(vs) == 0 {
		return "", err
	}
	who := map[string]bool{}
	var names []string
	for _, v := range vs {
		if n := s.who(v.Author); !who[n] {
			who[n] = true
			names = append(names, n)
		}
	}
	last := vs[len(vs)-1]
	if len(vs) == 1 {
		return fmt.Sprintf("version %d by %s, %s", last.Version, names[0], s.ago(last.CreatedAt)), nil
	}
	return fmt.Sprintf("versions %d–%d by %s, the latest %s", vs[0].Version, last.Version, strings.Join(names, ", "), s.ago(last.CreatedAt)), nil
}

// movedOn refuses a change that needs based_on when the doc is no longer
// at that version. what is the past participle of the change.
func (s *session) movedOn(ctx context.Context, cur store.Doc, basedOn int, what string) (*answer.Answer, error) {
	if basedOn == cur.Version {
		return nil, nil
	}
	if basedOn > cur.Version {
		a := badVersion(cur.Path, basedOn, cur.Version)
		return &a, nil
	}
	since, err := s.sinceText(ctx, cur, basedOn)
	if err != nil {
		return nil, err
	}
	fix := answer.C("doc", "history", "path", cur.Path)
	return &answer.Answer{
		Refusal: &answer.Refusal{Code: obs.Conflict, Fix: &fix, Why: fmt.Sprintf(
			"You read version %d, but the doc is now at version %d: %s. Nothing was %s; see what changed, then send based_on=%d.",
			basedOn, cur.Version, since, what, cur.Version)},
		Next: []answer.Call{answer.C("doc", "read", "path", cur.Path)},
	}, nil
}
