package verbtest

import (
	"context"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
)

// Settings stands in for Supabase's workspace settings functions
// (veratheon-supabase, migration 20261126000024), keeping just enough
// state to answer as they do. Calls counts the calls that change
// something, so a test can see a dry run made none.
type Settings struct {
	mu       sync.Mutex
	Now      func() time.Time
	S        supabase.Settings
	Taken    map[string]bool // slugs other workspaces of the organization hold
	Reserved map[string]bool
	Calls    int
	// TakeOnChange, when set, is taken by another workspace between the
	// check and the change: the race of two workspaces wanting one slug.
	TakeOnChange string
}

// NewSettings is a workspace "Finance" (slug finance) in organization acme.
func NewSettings(now func() time.Time) *Settings {
	return &Settings{Now: now, Taken: map[string]bool{"sales": true}, Reserved: map[string]bool{"settings": true, "admin": true},
		S: supabase.Settings{OrganizationID: "org-1", OrganizationSlug: "acme", OrganizationName: "Acme", Slug: "finance",
			Name: "Finance", Status: supabase.StatusActive, Visibility: supabase.VisibilityPrivate, CreatedAt: time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)}}
}

func (f *Settings) WorkspaceSettings(context.Context, string) (supabase.Settings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.S, nil
}

func (f *Settings) WorkspaceSlugStatus(_ context.Context, _, slug string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case slug == f.S.Slug:
		return supabase.SlugSame, nil
	case f.Reserved[slug]:
		return supabase.SlugReserved, nil
	case f.Taken[slug]:
		return supabase.SlugTaken, nil
	}
	return supabase.SlugFree, nil
}

func (f *Settings) ChangeWorkspaceSettings(_ context.Context, _ string, c supabase.SettingsChange) (supabase.SettingsDiff, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	if f.TakeOnChange != "" {
		f.Taken[f.TakeOnChange], f.TakeOnChange = true, ""
	}
	if f.S.ArchivedAt != nil || f.S.Status == supabase.StatusDeleting {
		return supabase.SettingsDiff{}, obs.E(obs.Conflict, "fake: archived or deleting", nil)
	}
	if c.Slug != nil && *c.Slug != f.S.Slug && f.Taken[*c.Slug] {
		return supabase.SettingsDiff{}, obs.E(obs.Conflict, "fake: slug taken", nil)
	}
	d := supabase.SettingsDiff{NameBefore: f.S.Name, SlugBefore: f.S.Slug, DescriptionBefore: f.S.Description}
	if c.Name != nil {
		f.S.Name = *c.Name
	}
	if c.Slug != nil {
		f.S.Slug = *c.Slug
	}
	if c.Description != nil {
		f.S.Description = *c.Description
	}
	d.NameAfter, d.SlugAfter, d.DescriptionAfter = f.S.Name, f.S.Slug, f.S.Description
	return d, nil
}

func (f *Settings) SetWorkspaceArchived(_ context.Context, _ string, archived bool) (*time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	switch {
	case !archived:
		f.S.ArchivedAt = nil
	case f.S.ArchivedAt == nil:
		now := f.Now()
		f.S.ArchivedAt = &now
	}
	return f.S.ArchivedAt, nil
}

func (f *Settings) RequestWorkspaceDeletion(_ context.Context, _, confirm string) (time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	if confirm != f.S.Slug {
		return time.Time{}, obs.E(obs.BadRequest, "fake: confirm mismatch", nil)
	}
	if f.S.Status != supabase.StatusDeleting {
		now := f.Now()
		deletes := now.Add(30 * 24 * time.Hour)
		f.S.Status, f.S.DeleteRequestedAt, f.S.DeletesAt = supabase.StatusDeleting, &now, &deletes
	}
	return *f.S.DeleteRequestedAt, nil
}

func (f *Settings) CancelWorkspaceDeletion(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	if f.S.Status != supabase.StatusDeleting {
		return "", obs.E(obs.Conflict, "fake: deletion not requested", nil)
	}
	if f.Now().After(*f.S.DeletesAt) {
		return "", obs.E(obs.Conflict, "fake: grace period over", nil)
	}
	f.S.Status, f.S.DeleteRequestedAt, f.S.DeletesAt = supabase.StatusActive, nil, nil
	return supabase.StatusActive, nil
}

func (f *Settings) SetWorkspaceVisibility(_ context.Context, _, visibility, confirm string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	if f.S.ArchivedAt != nil || f.S.Status == supabase.StatusDeleting {
		return "", obs.E(obs.Conflict, "fake: archived or deleting", nil)
	}
	if visibility == supabase.VisibilityPublic && confirm != f.S.Slug {
		return "", obs.E(obs.BadRequest, "fake: confirm mismatch", nil)
	}
	before := f.S.Visibility
	f.S.Visibility = visibility
	return before, nil
}
