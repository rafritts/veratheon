package library

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// SettingsView is the workspace's settings. The archived mark and items_kept
// live in the workspace file; the rest comes from the external settings store.
type SettingsView struct {
	Name         string           `json:"name"`
	Slug         string           `json:"slug"`
	Description  string           `json:"description"`
	Organization OrganizationView `json:"organization"`
	CreatedAt    time.Time        `json:"created_at"`
	Archived     *ArchivedView    `json:"archived"` // nil when not archived
	Deletion     *DeletionView    `json:"deletion"` // nil when not requested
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

// ReadSettings reads the settings for a call already inside the workspace:
// the external settings store values and the file's archived and items_kept marks.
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

func viewOf(s store.WorkspaceSettings) SettingsView {
	v := SettingsView{Name: s.Name, Slug: s.Slug, Description: s.Description, CreatedAt: s.CreatedAt,
		Organization: OrganizationView{ID: s.OrganizationID, Slug: s.OrganizationSlug, Name: s.OrganizationName}}
	if s.Status == store.StatusDeleting && s.DeleteRequestedAt != nil {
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
		line("  and deletion can be cancelled with library op=workspace delete=false.")
	}
	if v.Archived != nil {
		line("  ARCHIVED at %s by %s: everything can be read, nothing changed, until brought back with library op=workspace archive=false.", stamp(v.Archived.At), orNone(v.Archived.ByName))
	}
	line("  name: %s", v.Name)
	line("  slug: %s · organization %s (%s)", v.Slug, v.Organization.Name, v.Organization.Slug)
	line("  description: %s", orNone(v.Description))
	line("  created: %s", stamp(v.CreatedAt))
	line("  archived: %s", map[bool]string{true: "yes", false: "no"}[v.Archived != nil])
	line("  deletion: %s", map[bool]string{true: "requested", false: "not requested"}[v.Deletion != nil])
	fmt.Fprintf(&b, "  items_kept: %s (finished work-queue items; issues are never pruned)", v.ItemsKept)
	return answer.Answer{Body: b.String(), Next: settingsNext(v)}, nil
}

// settingsNext is what the caller can do with the settings from here.
func settingsNext(v SettingsView) []answer.Call {
	switch {
	case v.Deletion != nil:
		return []answer.Call{answer.C("library", "workspace", "delete", "false")}
	case v.Archived != nil:
		return []answer.Call{answer.C("library", "workspace", "archive", "false")}
	}
	return []answer.Call{answer.C("library", "workspace", "description", "…")}
}

// stamp is a time as the settings show it.
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }
