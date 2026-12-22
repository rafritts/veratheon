package library

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// settingsScene is a workspace with every kind of caller and Supabase's
// settings faked in memory.
type settingsScene struct {
	*verbtest.World
	v         verb.Verb
	sb        *verbtest.Settings
	forgotten int
	who       map[string]workspace.Credential
}

func newSettingsScene(t *testing.T) *settingsScene {
	w := verbtest.New(t)
	s := &settingsScene{World: w, sb: verbtest.NewSettings(w.Clock.Now)}
	s.v = New(Config{Settings: s.sb, Forget: func(string) { s.forgotten++ }})
	s.who = map[string]workspace.Credential{
		"guest":     w.Redeem("coder", store.KindGuest, store.RankNone),
		"working":   w.Redeem("ops-bot", store.KindBot, store.RankWorking),
		"librarian": w.Redeem("keeper", store.KindBot, store.RankLibrarian),
		"chief":     w.Redeem("chief", store.KindBot, store.RankChiefOfStaff),
		"human":     {HumanID: "h1"},
		"support":   {Support: "chk_1"},
		"developer": {Developer: true},
	}
	return s
}

func (s *settingsScene) do(who string, args verb.Args) answer.Answer {
	s.T.Helper()
	args = clone(args)
	if _, ok := args["why"]; !ok {
		args["why"] = "the human asked for it"
	}
	a := s.Do(s.A, s.who[who], s.v, "workspace", args)
	if n := len(a.Render()); n > maxAnswer {
		s.T.Errorf("library op=workspace answered %d bytes, over %d", n, maxAnswer)
	}
	return a
}

func clone(a verb.Args) verb.Args {
	out := verb.Args{}
	for k, v := range a {
		out[k] = v
	}
	return out
}

func (s *settingsScene) archived() bool {
	return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		_, ok, err := store.Archived(ctx, conn)
		return ok, err
	})
}

func (s *settingsScene) trail() []store.StructureChange {
	return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) ([]store.StructureChange, error) {
		return store.SettingChanges(ctx, conn, 50)
	})
}

// Who may do what, every caller against every action, from a fresh
// workspace each time (archived and deleting for the calls that undo them).
func TestSettingsWhoMayDoWhat(t *testing.T) {
	actions := []struct {
		name  string
		args  verb.Args
		setup func(s *settingsScene)
	}{
		{"read", verb.Args{}, nil},
		{"name", verb.Args{"name": "Money"}, nil},
		{"description", verb.Args{"description": "Invoices and budgets."}, nil},
		{"slug", verb.Args{"slug": "money"}, nil},
		{"archive", verb.Args{"archive": true}, nil},
		{"unarchive", verb.Args{"archive": false}, func(s *settingsScene) {
			verbtest.Want(s.T, s.do("chief", verb.Args{"archive": true}), obs.OK)
		}},
		{"delete", verb.Args{"delete": true, "confirm": "finance"}, nil},
		{"keep", verb.Args{"delete": false}, func(s *settingsScene) {
			verbtest.Want(s.T, s.do("human", verb.Args{"delete": true, "confirm": "finance"}), obs.OK)
		}},
	}
	ok, rank, support, dev := obs.OK, obs.RankRequired, obs.NotForSupport, obs.DeveloperReadOnly
	// A bot's delete=true is answered ok, but only leaves a desk request
	// for the human: checked below.
	want := map[string][]obs.Code{
		//            read name  desc  slug  arch  unarc del   keep
		"guest":     {ok, rank, rank, rank, rank, rank, ok, rank},
		"working":   {ok, rank, rank, rank, rank, rank, ok, rank},
		"librarian": {ok, ok, ok, rank, rank, rank, ok, rank},
		"chief":     {ok, ok, ok, ok, ok, ok, ok, ok},
		"human":     {ok, ok, ok, ok, ok, ok, ok, ok},
		"support":   {ok, ok, ok, support, support, support, support, support},
		"developer": {ok, dev, dev, dev, dev, dev, dev, dev},
	}
	for who, codes := range want {
		for i, act := range actions {
			t.Run(who+" "+act.name, func(t *testing.T) {
				s := newSettingsScene(t)
				if act.setup != nil {
					act.setup(s)
				}
				before := s.sb.Calls
				a := s.do(who, act.args)
				verbtest.Want(t, a, codes[i])
				if codes[i] != obs.OK && s.sb.Calls != before {
					t.Errorf("a refused call changed Supabase")
				}
				if act.name == "delete" && s.who[who].HumanID == "" && codes[i] == obs.OK {
					if s.sb.Calls != before || s.sb.S.Status == supabase.StatusDeleting {
						t.Errorf("a bot asked for deletion and Supabase changed")
					}
					if r := a.Render(); !strings.Contains(r, "Not done: only a human can ask for this workspace to be deleted") ||
						!strings.Contains(r, "on the website") || len(s.desk()) != 1 {
						t.Errorf("no desk request for the human, or not said:\n%s", r)
					}
				}
				if codes[i] == obs.RankRequired {
					r := a.Render()
					if !strings.Contains(r, "rank ") || !strings.Contains(r, "desk op=file") {
						t.Errorf("the refusal names no rank or no desk route:\n%s", r)
					}
				}
			})
		}
	}
}

func TestSettingsChangeIsRecordedWithWhy(t *testing.T) {
	s := newSettingsScene(t)
	a := s.do("chief", verb.Args{"name": "Money", "slug": "Money-Team", "description": "Invoices.", "why": "renamed by the team"})
	verbtest.Want(t, a, obs.OK)
	r := a.Render()
	for _, w := range []string{`name: "Finance" → "Money"`, `slug: "finance" → "money-team"`, "description: (none) → \"Invoices.\"",
		"old address acme/finance", "library op=workspace", "slug=finance", "Override"} {
		if w == "Override" {
			if strings.Contains(r, "override") {
				t.Errorf("a settings change is the Chief of Staff's own, not an override:\n%s", r)
			}
			continue
		}
		if !strings.Contains(r, w) {
			t.Errorf("answer lacks %q:\n%s", w, r)
		}
	}
	if s.sb.S.Name != "Money" || s.sb.S.Slug != "money-team" || s.sb.S.Description != "Invoices." {
		t.Fatalf("Supabase: %+v", s.sb.S)
	}
	rows := s.trail()
	if len(rows) != 3 {
		t.Fatalf("want three trail rows, got %+v", rows)
	}
	for _, row := range rows {
		if row.Why != "renamed by the team" || row.PrincipalID != "p_chief" || row.Kind != store.StructWorkspace {
			t.Errorf("trail row: %+v", row)
		}
	}
	// The same change again changes nothing and records nothing.
	verbtest.Want(t, s.do("chief", verb.Args{"name": "Money"}), obs.OK)
	if n := len(s.trail()); n != 3 {
		t.Errorf("an unchanged value was recorded: %d rows", n)
	}
}

func TestSettingsDryRunsChangeNothing(t *testing.T) {
	s := newSettingsScene(t)
	for _, args := range []verb.Args{
		{"name": "Money"}, {"slug": "money"}, {"description": "x"}, {"archive": true},
	} {
		args["dry_run"] = true
		a := s.do("chief", args)
		verbtest.Want(t, a, obs.OK)
		if !strings.Contains(a.Render(), "dry run") {
			t.Errorf("%v: no dry run said:\n%s", args, a.Render())
		}
	}
	if s.sb.Calls != 0 || s.archived() || len(s.trail()) != 0 || s.forgotten != 0 || s.sb.S.Name != "Finance" {
		t.Fatalf("a dry run changed something: calls %d archived %v trail %d", s.sb.Calls, s.archived(), len(s.trail()))
	}
	// A dry run still refuses what the change would refuse.
	verbtest.Want(t, s.do("chief", verb.Args{"slug": "sales", "dry_run": true}), obs.Conflict)
	verbtest.Want(t, s.do("human", verb.Args{"delete": true, "confirm": "nope", "dry_run": true}), obs.BadRequest)
	a := s.do("human", verb.Args{"delete": true, "confirm": "finance", "dry_run": true})
	verbtest.Want(t, a, obs.OK)
	if !strings.Contains(a.Render(), "dry run") || s.sb.S.Status == supabase.StatusDeleting || len(s.trail()) != 0 {
		t.Fatalf("the human's dry run of a deletion changed something:\n%s", a.Render())
	}
}

func TestSettingsSlugs(t *testing.T) {
	for _, c := range []struct {
		slug string
		code obs.Code
		says string
	}{
		{"sales", obs.Conflict, "Another workspace of organization acme has the slug sales"},
		{"settings", obs.BadRequest, "kept for Veratheon's own addresses"},
		{"-bad", obs.BadRequest, "3 to 40 lower case letters"},
		{"no--double", obs.BadRequest, "3 to 40 lower case letters"},
		{"ab", obs.BadRequest, "3 to 40 lower case letters"},
		{"finance", obs.OK, "nothing: the settings already were as asked"},
		{"money", obs.OK, `slug: "finance" → "money"`},
	} {
		s := newSettingsScene(t)
		a := s.do("chief", verb.Args{"slug": c.slug})
		verbtest.Want(t, a, c.code)
		if !strings.Contains(a.Render(), c.says) {
			t.Errorf("slug %s: answer lacks %q:\n%s", c.slug, c.says, a.Render())
		}
	}
	// Taken by another workspace between the check and the change.
	s := newSettingsScene(t)
	s.sb.TakeOnChange = "money"
	verbtest.Want(t, s.do("chief", verb.Args{"slug": "money"}), obs.Conflict)
	if s.sb.S.Slug != "finance" || len(s.trail()) != 0 {
		t.Fatalf("the race left a change: %s, %d rows", s.sb.S.Slug, len(s.trail()))
	}
}

func TestSettingsArgumentsAreChecked(t *testing.T) {
	s := newSettingsScene(t)
	for _, args := range []verb.Args{
		{"name": ""}, {"name": strings.Repeat("n", 101)}, {"name": "two\nlines"},
		{"description": strings.Repeat("d", 301)}, {"description": "a\rb"},
		{"archive": true, "name": "x"},
		{"confirm": "finance"}, {"delete": false, "confirm": "finance"}, {"archive": true, "delete": true, "confirm": "finance"},
	} {
		verbtest.Want(t, s.do("chief", args), obs.BadRequest)
	}
	// The slug typed back is the human's step: a human's deletion without
	// it is refused when it runs.
	for _, args := range []verb.Args{{"delete": true}, {"delete": true, "confirm": ""}} {
		verbtest.Want(t, s.do("human", args), obs.BadRequest)
	}
	verbtest.Want(t, s.do("chief", verb.Args{"name": strings.Repeat("é", 100)}), obs.OK)
	verbtest.Want(t, s.do("chief", verb.Args{"description": strings.Repeat("é", 300)}), obs.OK)
}

func TestArchiveRefusesChangesUntilBroughtBack(t *testing.T) {
	s := newSettingsScene(t)
	a := s.do("chief", verb.Args{"archive": true, "why": "the project is over"})
	verbtest.Want(t, a, obs.OK)
	if !s.archived() || s.sb.S.ArchivedAt == nil {
		t.Fatal("not archived in the file and in Supabase")
	}
	// Archiving again is a change like any other, and refused.
	verbtest.Want(t, s.do("chief", verb.Args{"archive": true}), obs.WorkspaceArchived)
	// Every change is refused, saying since when, by whom and who brings it back.
	for _, args := range []verb.Args{{"name": "Money"}, {"description": "x"}, {"slug": "money"}} {
		r := s.do("chief", args)
		verbtest.Want(t, r, obs.WorkspaceArchived)
		for _, w := range []string{"archived at", "by chief", "library op=workspace archive=false", "settings page"} {
			if !strings.Contains(r.Render(), w) {
				t.Errorf("archived refusal lacks %q:\n%s", w, r.Render())
			}
		}
	}
	// Reading works; the read says it is archived.
	r := s.do("working", verb.Args{})
	verbtest.Want(t, r, obs.OK)
	if !strings.Contains(r.Render(), "ARCHIVED at") {
		t.Errorf("the settings do not say archived:\n%s", r.Render())
	}
	// Deletion works while archived, and its cancellation.
	verbtest.Want(t, s.do("human", verb.Args{"delete": true, "confirm": "finance"}), obs.OK)
	verbtest.Want(t, s.do("chief", verb.Args{"delete": false}), obs.OK)
	// Brought back by the human; changes work again.
	verbtest.Want(t, s.do("human", verb.Args{"archive": false}), obs.OK)
	verbtest.Want(t, s.do("chief", verb.Args{"name": "Money"}), obs.OK)
	got := []string{}
	for _, row := range s.trail() {
		got = append(got, row.Target+":"+row.Before+">"+row.After)
	}
	want := "name:Finance>Money|archived:archived>in use|deletion:requested at"
	if j := strings.Join(got, "|"); !strings.HasPrefix(j, want) || !strings.Contains(j, "archived:in use>archived") {
		t.Errorf("trail: %s", j)
	}
}

// An archive on one machine refuses a write that lands after it on the
// other, though the other's copy of the file was taken before.
func TestArchiveRacesAWriteOnAnotherMachine(t *testing.T) {
	s := newSettingsScene(t)
	verbtest.Want(t, s.Do(s.B, s.who["chief"], s.v, "workspace", verb.Args{}), obs.OK) // B holds a copy now
	verbtest.Want(t, s.Do(s.A, s.who["chief"], s.v, "workspace", verb.Args{"archive": true}), obs.OK)
	a := s.Do(s.B, s.who["chief"], s.v, "workspace", verb.Args{"description": "late"})
	verbtest.Want(t, a, obs.WorkspaceArchived)
	if s.sb.S.Description != "" {
		t.Fatal("the late write reached Supabase")
	}
}

func TestDeletionRequestAndCancel(t *testing.T) {
	s := newSettingsScene(t)
	verbtest.Want(t, s.do("chief", verb.Args{"delete": false}), obs.Conflict) // nothing to cancel
	a := s.do("human", verb.Args{"delete": true, "confirm": "finance", "why": "the team moved"})
	verbtest.Want(t, a, obs.OK)
	deletes := s.Clock.Now().Add(30 * 24 * time.Hour).UTC().Format("2006-01-02 15:04 UTC")
	if !strings.Contains(a.Render(), deletes) || s.sb.S.Status != supabase.StatusDeleting || s.forgotten != 1 {
		t.Fatalf("request: forgotten %d\n%s", s.forgotten, a.Render())
	}
	// Asked again: nothing changes, nothing more recorded.
	verbtest.Want(t, s.do("human", verb.Args{"delete": true, "confirm": "finance"}), obs.OK)
	if n := len(s.trail()); n != 1 {
		t.Fatalf("a repeated request was recorded: %d rows", n)
	}
	r := s.do("librarian", verb.Args{})
	if !strings.Contains(r.Render(), "DELETION REQUESTED") {
		t.Errorf("the settings do not say deletion was requested:\n%s", r.Render())
	}
	verbtest.Want(t, s.do("chief", verb.Args{"delete": false}), obs.OK)
	if s.sb.S.Status != supabase.StatusActive || s.forgotten != 3 {
		t.Fatalf("cancel: %s forgotten %d", s.sb.S.Status, s.forgotten)
	}
	// Past the grace period, cancelling is refused.
	verbtest.Want(t, s.do("human", verb.Args{"delete": true, "confirm": "finance"}), obs.OK)
	s.Clock.Advance(31 * 24 * time.Hour)
	r = s.do("chief", verb.Args{"delete": false})
	verbtest.Want(t, r, obs.Conflict)
	if !strings.Contains(r.Render(), "30 days") {
		t.Errorf("refusal: %s", r.Render())
	}
}

func (s *settingsScene) desk() []store.DeskRequest {
	return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) ([]store.DeskRequest, error) {
		d, _, err := store.DeskList(ctx, conn, store.DeskFilter{OpenOnly: true, Limit: 100})
		return d, err
	})
}

// Only the human asks for deletion or makes the workspace public (the
// owner, 2026-12-10). A Chief of Staff told to by injected text gets a
// desk request for the human and a plain "not done", whatever it sends;
// asking again files no second request. The human still does both.
func TestOnlyTheHumanPublishesOrDeletes(t *testing.T) {
	s := newSettingsScene(t)
	for _, args := range []verb.Args{
		{"visibility": "public", "confirm": "finance"}, {"visibility": "public"}, {"visibility": "public", "confirm": "wrong"},
	} {
		a := s.do("chief", args)
		verbtest.Want(t, a, obs.OK)
		r := a.Render()
		for _, w := range []string{"Not done: only a human can make this workspace public", "left on the desk for them as d1", "on the website", "desk op=list"} {
			if !strings.Contains(r, w) {
				t.Errorf("%v: answer lacks %q:\n%s", args, w, r)
			}
		}
		if strings.Contains(r, "confirm=finance") {
			t.Errorf("the answer hands the bot the slug to type back:\n%s", r)
		}
	}
	a := s.do("chief", verb.Args{"delete": true, "confirm": "finance"})
	verbtest.Want(t, a, obs.OK)
	if r := a.Render(); !strings.Contains(r, "Not done: only a human can ask for this workspace to be deleted") || !strings.Contains(r, "d2") {
		t.Errorf("deletion answer:\n%s", r)
	}
	if s.sb.Calls != 0 || s.sb.S.Visibility != supabase.VisibilityPrivate || s.sb.S.Status == supabase.StatusDeleting ||
		s.fileVisibility() != "" || len(s.trail()) != 0 || s.forgotten != 0 {
		t.Fatalf("a bot's call changed the workspace: calls %d visibility %s status %s", s.sb.Calls, s.sb.S.Visibility, s.sb.S.Status)
	}
	d := s.desk()
	if len(d) != 2 || d[0].FiledBy != "p_chief" || !strings.Contains(d[0].Ask, "make this workspace public") ||
		!strings.Contains(d[1].Ask, "deleted") || d[0].Why != "the human asked for it" {
		t.Fatalf("desk: %+v", d)
	}
	// The human does both, and the bot's neighbouring powers stay.
	verbtest.Want(t, s.do("human", goPublic), obs.OK)
	if s.sb.S.Visibility != supabase.VisibilityPublic {
		t.Fatal("the human could not make it public")
	}
	a = s.do("chief", goPrivate)
	verbtest.Want(t, a, obs.OK)
	if r := a.Render(); strings.Contains(r, "confirm=finance") || !strings.Contains(r, "only the human makes the workspace public again") {
		t.Errorf("going private offers a bot an undo it cannot make:\n%s", r)
	}
	verbtest.Want(t, s.do("human", verb.Args{"delete": true, "confirm": "finance"}), obs.OK)
	verbtest.Want(t, s.do("chief", verb.Args{"delete": false}), obs.OK)
	verbtest.Want(t, s.do("chief", verb.Args{"archive": true}), obs.OK)
}
