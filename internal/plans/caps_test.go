package plans

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/blobs/memblobs"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
)

func TestBlobCap(t *testing.T) {
	ctx := context.Background()
	b, _ := newBook(&source{ps: supabase.PlanStatus{Status: supabase.StatusActive, Caps: caps(1 << 20)}})
	mem := memblobs.New()
	capped := b.CapBlobs(mem)

	// Nothing known yet: nothing refused.
	if err := capped.Put(ctx, blobs.Key(ws, strings.Repeat("a", 64)), bytes.NewReader(make([]byte, 600)), 600, ""); err != nil {
		t.Fatal(err)
	}
	_, _ = b.Get(ctx, ws)
	err := capped.Put(ctx, blobs.Key(ws, strings.Repeat("b", 64)), bytes.NewReader(make([]byte, 600)), 600, "")
	if obs.CodeOf(err) != obs.SizeCap || !strings.Contains(refusalSay(err), "600 B stored of 1.0 kB") {
		t.Fatalf("over the blob cap: %v", err)
	}
	if _, err := capped.SignPut(ctx, blobs.UploadKey(ws, "u0123456789abcdef01234567"), 500, "", time.Minute); obs.CodeOf(err) != obs.SizeCap {
		t.Fatalf("upload address over the blob cap: %v", err)
	}
	if err := capped.Put(ctx, blobs.Key(ws, strings.Repeat("c", 64)), bytes.NewReader(make([]byte, 400)), 400, ""); err != nil {
		t.Fatalf("within the cap: %v", err)
	}
	// Another workspace is counted on its own.
	other := "6b1f8d0e-0000-4000-8000-000000000002"
	if err := capped.Put(ctx, blobs.Key(other, strings.Repeat("d", 64)), bytes.NewReader(make([]byte, 900)), 900, ""); err != nil {
		t.Fatalf("other workspace: %v", err)
	}
}

func TestPrincipalCap(t *testing.T) {
	ctx := context.Background()
	b, _ := newBook(&source{ps: supabase.PlanStatus{Status: supabase.StatusActive, Caps: caps(1 << 20)}})
	conn := workFile(t)
	mustExec(t, conn, `CREATE TABLE v_principals (id TEXT, kind TEXT, state TEXT)`)
	mustExec(t, conn, `INSERT INTO v_principals VALUES ('h', 'human', 'active'), ('b1', 'bot', 'active'), ('g1', 'guest', 'evicted')`)
	if err := b.CheckPrincipal(ctx, conn, ws, store.KindBot); err != nil {
		t.Fatalf("unknown plan refused: %v", err)
	}
	_, _ = b.Get(ctx, ws)
	if err := b.CheckPrincipal(ctx, conn, ws, store.KindGuest); err != nil {
		t.Fatalf("second of two: %v", err)
	}
	mustExec(t, conn, `INSERT INTO v_principals VALUES ('g2', 'guest', 'active')`)
	if err := b.CheckPrincipal(ctx, conn, ws, store.KindBot); obs.CodeOf(err) != obs.PlanCap ||
		!strings.Contains(refusalSay(err), "already has 2 bots and guests") {
		t.Fatalf("third bot: %v", err)
	}
	// Humans are counted by seat (CheckSeat), never from the file.
	if err := b.CheckPrincipal(ctx, conn, ws, store.KindHuman); err != nil {
		t.Fatalf("a human first seen in the file: %v", err)
	}
}

func TestSeatCap(t *testing.T) {
	ctx := context.Background()
	c := caps(1 << 20)
	c.MaxHumans = 3
	b, _ := newBook(&source{ps: supabase.PlanStatus{Status: supabase.StatusActive, Caps: c}})
	for seat := 1; seat <= 3; seat++ {
		if err := b.CheckSeat(ctx, ws, seat, 5); err != nil {
			t.Fatalf("seat %d of a cap of 3: %v", seat, err)
		}
	}
	err := b.CheckSeat(ctx, ws, 4, 5)
	if obs.CodeOf(err) != obs.HumansCap {
		t.Fatalf("seat 4 of a cap of 3: %v", err)
	}
	if s := refusalSay(err); !strings.Contains(s, "This workspace's plan lets in 3 humans, and its organization has 5 members") ||
		!strings.Contains(s, "you are number 4") || !strings.Contains(s, "owners first") || !strings.Contains(s, "removing a member") {
		t.Fatalf("sentence: %q", s)
	}

	// No plan: the service's caps for one, and no plan offered.
	b2 := New(Config{Source: &source{ps: supabase.PlanStatus{Status: supabase.StatusActive}},
		Default: supabase.Caps{MaxFileBytes: 1 << 20, MaxBlobBytes: 1 << 20, MaxBots: 3, MaxHumans: 1}})
	if err := b2.CheckSeat(ctx, ws, 1, 2); err != nil {
		t.Fatalf("the first seat with no plan: %v", err)
	}
	s := refusalSay(b2.CheckSeat(ctx, ws, 2, 2))
	if !strings.Contains(s, "A workspace with no plan lets in 1 human, and its organization has 2 members") ||
		!strings.Contains(s, "Starter plan's caps") || strings.Contains(s, "plan with more humans") {
		t.Fatalf("no-plan sentence: %q", s)
	}

	// Unknown account: nothing is refused.
	b3, _ := newBook(&source{err: obs.E(obs.AccountsUnreachable, "down", nil)})
	if err := b3.CheckSeat(ctx, ws, 9, 9); err != nil {
		t.Fatalf("unknown account refused: %v", err)
	}
}

func refusalSay(err error) string {
	var s interface{ Say() string }
	if errorsAs(err, &s) {
		return s.Say()
	}
	return ""
}
