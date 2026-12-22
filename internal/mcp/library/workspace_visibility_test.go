package library

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var (
	goPublic  = verb.Args{"visibility": "public", "confirm": "finance"}
	goPrivate = verb.Args{"visibility": "private"}
)

func (s *settingsScene) fileVisibility() string {
	return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		v, _, err := store.WorkspaceSetting(ctx, conn, store.SettingVisibility)
		return v, err
	})
}

// Every caller against both changes, from a fresh workspace each time.
func TestVisibilityWhoMayChangeIt(t *testing.T) {
	ok, rank, support, dev := obs.OK, obs.RankRequired, obs.NotForSupport, obs.DeveloperReadOnly
	want := map[string][2]obs.Code{
		//            public private; a bot's public only leaves a desk request
		"guest":     {ok, rank},
		"working":   {ok, rank},
		"librarian": {ok, rank},
		"chief":     {ok, ok},
		"human":     {ok, ok},
		"support":   {support, support},
		"developer": {dev, dev},
	}
	for who, codes := range want {
		for i, act := range []verb.Args{goPublic, goPrivate} {
			t.Run(who+" "+act["visibility"].(string), func(t *testing.T) {
				s := newSettingsScene(t)
				if i == 1 {
					verbtest.Want(t, s.do("human", goPublic), obs.OK)
				}
				before, rows := s.sb.Calls, len(s.trail())
				a := s.do(who, act)
				verbtest.Want(t, a, codes[i])
				if codes[i] != obs.OK {
					if s.sb.Calls != before || len(s.trail()) != rows {
						t.Errorf("a refused call changed something")
					}
					if codes[i] == obs.RankRequired && !strings.Contains(a.Render(), "desk op=file") {
						t.Errorf("the refusal names no desk route:\n%s", a.Render())
					}
					return
				}
				if i == 0 && s.who[who].HumanID == "" {
					if s.sb.Calls != before || s.sb.S.Visibility != supabase.VisibilityPrivate || len(s.desk()) != 1 {
						t.Errorf("a bot made the workspace public, or left no desk request")
					}
					return
				}
				if s.sb.S.Visibility != act["visibility"] || s.fileVisibility() != act["visibility"] {
					t.Errorf("Supabase %q, file %q", s.sb.S.Visibility, s.fileVisibility())
				}
			})
		}
	}
	// A visitor reaches no change at all.
	s := newSettingsScene(t)
	verbtest.Want(t, s.Do(s.A, workspace.Credential{Visitor: true}, s.v, "workspace", goPrivate), obs.NoCredential)
}

func TestVisibilityConfirm(t *testing.T) {
	s := newSettingsScene(t)
	for _, args := range []verb.Args{
		{"visibility": "public"}, {"visibility": "public", "confirm": ""}, {"visibility": "open"},
		{"visibility": "private", "confirm": "finance"}, {"visibility": "public", "confirm": "finance", "name": "x"},
		{"visibility": "private", "archive": true}, {"visibility": "private", "delete": false},
	} {
		verbtest.Want(t, s.do("human", args), obs.BadRequest)
	}
	a := s.do("human", verb.Args{"visibility": "public", "confirm": "wrong"})
	verbtest.Want(t, a, obs.BadRequest)
	if !strings.Contains(a.Render(), "confirm=finance") {
		t.Errorf("the refusal offers no corrected call:\n%s", a.Render())
	}
	if s.sb.Calls != 0 || s.sb.S.Visibility != supabase.VisibilityPrivate {
		t.Fatal("a refused confirmation changed Supabase")
	}
	verbtest.Want(t, s.do("human", verb.Args{"visibility": "PUBLIC", "confirm": "finance"}), obs.OK)
}

func TestVisibilityReceiptsAndTrail(t *testing.T) {
	s := newSettingsScene(t)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := store.InsertNote(ctx, conn, "ops/runbook.md", "Runbook", "# Runbook\n", "p_chief", now)
		return err
	})
	dry := clone(goPublic)
	dry["dry_run"] = true
	a := s.do("human", dry)
	verbtest.Want(t, a, obs.OK)
	r := a.Render()
	for _, w := range []string{"dry run", "PUBLIC", "1 notes", "0 docs", "0 tables", "stays hidden", "the desk, comments"} {
		if !strings.Contains(r, w) {
			t.Errorf("dry run lacks %q:\n%s", w, r)
		}
	}
	if s.sb.Calls != 0 || len(s.trail()) != 0 || s.forgotten != 0 || s.fileVisibility() != "" {
		t.Fatal("the dry run changed something")
	}

	a = s.do("human", verb.Args{"visibility": "public", "confirm": "finance", "why": "open source project"})
	verbtest.Want(t, a, obs.OK)
	if r := a.Render(); !strings.Contains(r, "visibility=private") || !strings.Contains(r, "1 notes") {
		t.Errorf("receipt lacks the undo or the counts:\n%s", r)
	}
	if s.forgotten != 1 {
		t.Errorf("the account cache was not forgotten")
	}
	// Again: nothing changes, nothing recorded.
	verbtest.Want(t, s.do("human", goPublic), obs.OK)
	read := s.do("working", verb.Args{})
	if r := read.Render(); !strings.Contains(r, "PUBLIC: anything filed here") || !strings.Contains(r, "visibility: public") {
		t.Errorf("the settings read does not say public:\n%s", r)
	}
	a = s.do("human", verb.Args{"visibility": "private", "why": "done sharing"})
	verbtest.Want(t, a, obs.OK)
	if r := a.Render(); !strings.Contains(r, "confirm=finance") {
		t.Errorf("going private offers no undo:\n%s", r)
	}
	got := []string{}
	for _, row := range s.trail() {
		got = append(got, row.Target+":"+row.Before+">"+row.After+":"+row.Why)
	}
	if j := strings.Join(got, "|"); j != "visibility:public>private:done sharing|visibility:private>public:open source project" {
		t.Errorf("trail: %s", j)
	}
	if r := s.do("working", verb.Args{}).Render(); strings.Contains(r, "PUBLIC") || !strings.Contains(r, "visibility: private") {
		t.Errorf("the settings read still says public:\n%s", r)
	}
}

// Archived or deleting, the visibility stays as it is; restoring and
// renaming keep it.
func TestVisibilityWhileArchivedOrDeleting(t *testing.T) {
	s := newSettingsScene(t)
	verbtest.Want(t, s.do("human", goPublic), obs.OK)
	verbtest.Want(t, s.do("chief", verb.Args{"archive": true}), obs.OK)
	verbtest.Want(t, s.do("chief", goPrivate), obs.WorkspaceArchived)
	verbtest.Want(t, s.do("chief", verb.Args{"archive": false}), obs.OK)
	verbtest.Want(t, s.do("chief", verb.Args{"slug": "money", "name": "Money"}), obs.OK)
	if s.sb.S.Visibility != supabase.VisibilityPublic || s.fileVisibility() != supabase.VisibilityPublic {
		t.Fatalf("archiving or renaming changed the visibility: %q %q", s.sb.S.Visibility, s.fileVisibility())
	}
	verbtest.Want(t, s.do("human", verb.Args{"delete": true, "confirm": "money"}), obs.OK)
	a := s.do("chief", goPrivate)
	if a.Refusal == nil {
		t.Fatalf("a change while deleting was served:\n%s", a.Render())
	}
	verbtest.Want(t, s.do("chief", verb.Args{"delete": false}), obs.OK)
	if s.sb.S.Visibility != supabase.VisibilityPublic {
		t.Fatal("keeping the workspace changed the visibility")
	}
}
