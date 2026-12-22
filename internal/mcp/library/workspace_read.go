package library

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// SettingsView is the workspace's settings as a bot and the settings page
// see them. The archived mark is the file's, which is what is enforced; the
// rest is Supabase's.
type SettingsView struct {
	Name         string           `json:"name"`
	Slug         string           `json:"slug"`
	Description  string           `json:"description"`
	Organization OrganizationView `json:"organization"`
	CreatedAt    time.Time        `json:"created_at"`
	Archived     *ArchivedView    `json:"archived"` // nil when not archived
	Deletion     *DeletionView    `json:"deletion"` // nil when not requested
	// Visibility is "private" or "public", as Supabase holds it: what the
	// website serves visitors by.
	Visibility string `json:"visibility"`
	// ItemsKept is "forever" or "Nd": how long finished work-queue items
	// are kept. The file's own setting.
	ItemsKept string `json:"items_kept"`
}

// OrganizationView is the organization the workspace belongs to.
type OrganizationView struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// ArchivedView is when the workspace was archived and by whom.
type ArchivedView struct {
	At     time.Time `json:"at"`
	ByID   string    `json:"by_id"`
	ByName string    `json:"by_name"`
}

// DeletionView is a requested deletion: when it was asked for and when it
// takes effect.
type DeletionView struct {
	RequestedAt time.Time `json:"requested_at"`
	DeletesAt   time.Time `json:"deletes_at"`
}

// ReadSettings reads the settings for a call already inside the
// workspace: Supabase's values and the file's archived mark.
func ReadSettings(ctx context.Context, tx *workspace.Tx, src Settings) (SettingsView, error) {
	if src == nil {
		return SettingsView{}, errNoSettings
	}
	s, err := src.WorkspaceSettings(ctx, tx.WorkspaceID)
	if err != nil {
		return SettingsView{}, err
	}
	v := viewOf(s)
	a, ok, err := store.Archived(ctx, tx.Conn)
	if err != nil {
		return SettingsView{}, err
	}
	if ok {
		v.Archived = &ArchivedView{At: a.At, ByID: a.By, ByName: a.ByName}
	}
	if v.ItemsKept, err = store.ItemsKept(ctx, tx.Conn); err != nil {
		return SettingsView{}, err
	}
	return v, nil
}

func viewOf(s supabase.Settings) SettingsView {
	vis := s.Visibility
	if vis == "" {
		vis = store.VisibilityPrivate
	}
	v := SettingsView{Name: s.Name, Slug: s.Slug, Description: s.Description, CreatedAt: s.CreatedAt, Visibility: vis,
		Organization: OrganizationView{ID: s.OrganizationID, Slug: s.OrganizationSlug, Name: s.OrganizationName}}
	if s.Status == supabase.StatusDeleting && s.DeleteRequestedAt != nil {
		d := &DeletionView{RequestedAt: *s.DeleteRequestedAt}
		if s.DeletesAt != nil {
			d.DeletesAt = *s.DeletesAt
		}
		v.Deletion = d
	}
	return v
}

func (l *lib) readSettings(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
	v, err := ReadSettings(ctx, tx, l.cfg.Settings)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("library: workspace %s", v.Name)
	if v.Deletion != nil {
		line("  DELETION REQUESTED at %s: it is deleted for good at %s. Until then only these settings, enter op=briefing and watch op=overview are served,", stamp(v.Deletion.RequestedAt), stamp(v.Deletion.DeletesAt))
		line("  and a Chief of Staff can keep it with library op=workspace delete=false (the human can, on the settings page).")
	}
	if v.Visibility == store.VisibilityPublic {
		line("  %s", publicWarning)
	}
	if v.Archived != nil {
		line("  ARCHIVED at %s by %s: everything can be read, nothing changed, until a Chief of Staff or the human brings it back.", stamp(v.Archived.At), orNone(v.Archived.ByName))
	}
	line("  name: %s", v.Name)
	line("  slug: %s · organization %s (%s)", v.Slug, v.Organization.Name, v.Organization.Slug)
	line("  description: %s", orNone(v.Description))
	line("  created: %s", stamp(v.CreatedAt))
	line("  visibility: %s", v.Visibility)
	line("  archived: %s", map[bool]string{true: "yes", false: "no"}[v.Archived != nil])
	line("  deletion: %s", map[bool]string{true: "requested", false: "not requested"}[v.Deletion != nil])
	line("  items_kept: %s (finished work-queue items; issues are never pruned)", v.ItemsKept)
	b.WriteString("Who changes what: name, description and items_kept, the librarian and up; slug, making it private, archive and cancelling a deletion, the Chief of Staff; making it public and asking for deletion, the human only, on the website (a bot asking leaves a desk request); the human, all of it.")
	return answer.Answer{Body: b.String(), Next: settingsNext(tx, v)}, nil
}

// settingsNext is what the caller can do with the settings from here.
func settingsNext(tx *workspace.Tx, v SettingsView) []answer.Call {
	r := tx.Caller.Rank
	own := r == store.RankChiefOfStaff || r == store.RankHuman
	switch {
	case v.Deletion != nil && own:
		return []answer.Call{answer.C("library", "workspace", "delete", "false")}
	case v.Archived != nil && own:
		return []answer.Call{answer.C("library", "workspace", "archive", "false")}
	case v.Archived != nil, v.Deletion != nil:
		return nil
	case own || r == store.RankLibrarian:
		return []answer.Call{answer.C("library", "workspace", "description", "…")}
	}
	return []answer.Call{answer.C("look", "")}
}

// publicWarning is the settings read's line while the workspace is
// public; the briefing and watch op=overview carry their own.
const publicWarning = "PUBLIC: anything filed here can be read by anyone on the internet, on the website. A Chief of Staff makes it private with library op=workspace visibility=private (the human can, on the settings page)."

// stamp is a time as the settings show it.
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }
