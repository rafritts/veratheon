package staff

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func TestAppointAndEvict(t *testing.T) {
	w := verbtest.New(t)
	codes := &recorder{}
	v := New(library.Config{Codes: codes, MCPURL: "https://mcp.veratheon.test/mcp"})
	chief := w.Redeem("chief", store.KindBot, store.RankChiefOfStaff)

	a := w.Do(w.A, chief, v, "appoint", verb.Args{"purpose": "Keep the books in order."})
	verbtest.Want(t, a, obs.OK)
	for _, want := range []string{"makes a librarian", `"name": "librarian"`, "librarian: none yet"} {
		if !strings.Contains(a.Render(), want) {
			t.Errorf("missing %q in:\n%s", want, a.Render())
		}
	}

	w.Redeem("keeper", store.KindBot, store.RankLibrarian)
	again := w.Do(w.A, chief, v, "appoint", nil)
	verbtest.Want(t, again, obs.Conflict)
	if !strings.Contains(again.Render(), "already has a librarian, keeper") || again.Refusal.Fix.String() != "staff op=appoint replace=true" {
		t.Fatalf("a second appointment does not offer replacing:\n%s", again.Render())
	}
	dry := w.Do(w.A, chief, v, "appoint", verb.Args{"replace": true, "dry_run": true})
	verbtest.Want(t, dry, obs.OK)
	if !strings.Contains(dry.Render(), "keeper evicted") {
		t.Fatalf("the preview does not say who goes:\n%s", dry.Render())
	}
	verbtest.Want(t, w.Do(w.A, chief, v, "evict", verb.Args{"who": "@chief"}), obs.RankRequired)
	verbtest.Want(t, w.Do(w.A, chief, v, "evict", verb.Args{"who": "@keeper"}), obs.OK)
	gone := verbtest.Read(w, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		p, err := store.PrincipalByName(ctx, conn, "keeper")
		return p.Evicted, err
	})
	if !gone {
		t.Fatal("the librarian was not evicted")
	}
	verbtest.Want(t, w.Do(w.A, chief, v, "appoint", nil), obs.OK)
	if codes.n != 2 {
		t.Fatalf("%d librarian codes recorded in Supabase, want 2 (none for the refusal or the dry run)", codes.n)
	}
}

// An appointment whose code cannot be recorded in Supabase is refused and
// keeps nothing, so a retry with the same request id runs again.
func TestAppointRefusedWhenTheCodeIsNotRecorded(t *testing.T) {
	w := verbtest.New(t)
	codes := &recorder{fail: true}
	v := New(library.Config{Codes: codes, MCPURL: "https://mcp.veratheon.test/mcp"})
	chief := w.Redeem("chief", store.KindBot, store.RankChiefOfStaff)
	verbtest.Want(t, w.Do(w.A, chief, v, "appoint", verb.Args{"request_id": "r-1"}), obs.AccountsUnreachable)
	codes.fail = false
	a := w.Do(w.A, chief, v, "appoint", verb.Args{"request_id": "r-1"})
	verbtest.Want(t, a, obs.OK)
	if codes.n != 1 {
		t.Fatalf("%d codes recorded after the retry, want 1", codes.n)
	}
}

type recorder struct {
	n    int
	fail bool
}

func (r *recorder) RecordCode(context.Context, string, string) (time.Time, error) {
	if r.fail {
		return time.Time{}, obs.E(obs.AccountsUnreachable, "supabase down in the test", nil)
	}
	r.n++
	return time.Time{}, nil
}
