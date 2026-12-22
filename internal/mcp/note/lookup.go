package note

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// load reads the live note at path; found is false when there is none.
func load(ctx context.Context, tx *workspace.Tx, path string) (store.Note, bool, error) {
	n, err := store.NoteByPath(ctx, tx.Conn, path)
	switch {
	case err == nil:
		return n, true, nil
	case obs.CodeOf(err) == obs.NotFound:
		return store.Note{}, false, nil
	}
	return store.Note{}, false, err
}

// Closest returns up to three readable note paths near path. Only notes the
// caller may read are offered, so a near miss shows nothing it could not
// have listed.
func Closest(ctx context.Context, tx *workspace.Tx, gate *grantcheck.Gate, path string) ([]string, error) {
	all, err := store.NoteInfosUnder(ctx, tx.Conn, "")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, n := range all {
		ok, err := gate.Readable(n.Path)
		if err != nil {
			return nil, err
		}
		if ok {
			paths = append(paths, n.Path)
		}
	}
	return refs.Nearest(path, paths, 3), nil
}

// noSuchNote is the refusal for a path with no note. fix, given the
// closest path, is the call that would work with it.
func noSuchNote(ctx context.Context, tx *workspace.Tx, gate *grantcheck.Gate, path string, fix func(closest string) answer.Call) (answer.Answer, error) {
	if now, err := locate.NowAt(ctx, tx, gate.Readable, "note", path); err != nil {
		return answer.Answer{}, err
	} else if now != "" {
		f := fix(now)
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Fix: &f,
			Why: "There is no note at " + path + " now; the note that was there, or was made from it, is at " + now + "."}}, nil
	}
	closest, err := Closest(ctx, tx, gate, path)
	if err != nil {
		return answer.Answer{}, err
	}
	r := &answer.Refusal{Code: obs.NotFound, Why: "There is no note at " + path + ".", Closest: closest}
	a := answer.Answer{Refusal: r}
	if len(closest) > 0 {
		f := fix(closest[0])
		r.Fix = &f
	}
	a.Next = append(a.Next, answer.FindFor(path), answer.LookAt(itempath.FolderOf(path)))
	return a, nil
}

// badVersion is the refusal for a version the note never had.
func badVersion(path string, asked, current int) answer.Answer {
	fix := answer.C("note", "read", "path", path)
	return answer.Answer{Refusal: &answer.Refusal{
		Code: obs.NotFound,
		Why:  fmt.Sprintf("Note %s has no version %d; it is at version %d.", path, asked, current),
		Fix:  &fix,
	}}
}

// loadAny reads the live note at path or, when there is none, the note
// most recently removed from it, so its history can still be read and the
// removal undone.
func loadAny(ctx context.Context, tx *workspace.Tx, path string) (store.Note, bool, error) {
	n, found, err := load(ctx, tx, path)
	if err != nil || found {
		return n, found, err
	}
	n, err = store.RemovedNoteByPath(ctx, tx.Conn, path)
	switch {
	case err == nil:
		return n, true, nil
	case obs.CodeOf(err) == obs.NotFound:
		return store.Note{}, false, nil
	}
	return store.Note{}, false, err
}
