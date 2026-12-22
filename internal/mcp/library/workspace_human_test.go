package library

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// every is the whole desk, open and resolved, oldest first.
func (s *settingsScene) every() []store.DeskRequest {
	return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) ([]store.DeskRequest, error) {
		d, _, err := store.DeskList(ctx, conn, store.DeskFilter{Limit: 100})
		return d, err
	})
}

// The request a bot left for the human once outlived the human's act: it
// stayed open after the human made the workspace public, and after the
// human asked for deletion it could not be closed at all, the workspace
// refusing every desk call. The act now resolves it, done, in the same
// change; a bot asking again later files a new one, and a bot asking for
// what is already so files nothing.
func TestTheHumansActResolvesTheRequest(t *testing.T) {
	s := newSettingsScene(t)
	verbtest.Want(t, s.do("working", goPublic), obs.OK)
	d := s.every()
	if len(d) != 1 || d[0].HumanOnly != store.HumanOnlyVisibility || d[0].State != store.DeskOpen {
		t.Fatalf("filed: %+v", d)
	}
	a := s.do("human", goPublic)
	verbtest.Want(t, a, obs.OK)
	if r := a.Render(); !strings.Contains(r, "d1, a bot's request for this, resolved done") {
		t.Errorf("the human is not told the request was resolved:\n%s", r)
	}
	d = s.every()
	if d[0].State != store.DeskDone || d[0].ResolvedBy == "" || !strings.Contains(d[0].Note, "the workspace was made public") {
		t.Fatalf("not resolved by the act: %+v", d[0])
	}
	// Already public: nothing to leave for the human.
	a = s.do("chief", goPublic)
	verbtest.Want(t, a, obs.OK)
	if r := a.Render(); !strings.Contains(r, "already public") || len(s.every()) != 1 {
		t.Fatalf("asked while public:\n%s", r)
	}
	// Private again; a new ask is a new request.
	verbtest.Want(t, s.do("chief", goPrivate), obs.OK)
	verbtest.Want(t, s.do("chief", goPublic), obs.OK)
	if d = s.every(); len(d) != 2 || d[1].State != store.DeskOpen || d[1].HumanOnly != store.HumanOnlyVisibility {
		t.Fatalf("after private again: %+v", d)
	}

	// Deletion, asked for by a bot while archived (which works, as the
	// human's deletion does), is resolved by the human asking for it,
	// while archived.
	verbtest.Want(t, s.do("chief", verb.Args{"archive": true}), obs.OK)
	verbtest.Want(t, s.do("librarian", verb.Args{"delete": true}), obs.OK)
	del := s.every()[2]
	if del.HumanOnly != store.HumanOnlyDeletion || del.State != store.DeskOpen {
		t.Fatalf("deletion request: %+v", del)
	}
	verbtest.Want(t, s.do("human", verb.Args{"delete": true, "confirm": "finance"}), obs.OK)
	if del = s.every()[2]; del.State != store.DeskDone || !strings.Contains(del.Note, "deletion was requested") {
		t.Fatalf("deletion request not resolved by the act: %+v", del)
	}
	// While deletion is pending, a bot's ask files nothing.
	a = s.do("chief", verb.Args{"delete": true})
	verbtest.Want(t, a, obs.OK)
	if r := a.Render(); !strings.Contains(r, "already asked for this workspace's deletion") || len(s.every()) != 3 {
		t.Fatalf("asked while deleting:\n%s", r)
	}
	// Cancelled: the resolved request stays resolved; a new ask is new.
	verbtest.Want(t, s.do("chief", verb.Args{"delete": false}), obs.OK)
	if d = s.every(); d[2].State != store.DeskDone {
		t.Fatalf("cancelling touched the resolved request: %+v", d[2])
	}
	verbtest.Want(t, s.do("chief", verb.Args{"delete": true}), obs.OK)
	if d = s.every(); len(d) != 4 || d[3].State != store.DeskOpen || d[3].HumanOnly != store.HumanOnlyDeletion {
		t.Fatalf("after cancelling: %+v", d)
	}
	// The open visibility request (d2) is untouched by all of it.
	if d[1].State != store.DeskOpen {
		t.Fatalf("d2: %+v", d[1])
	}
}
