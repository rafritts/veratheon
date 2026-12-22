package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// v_meta keys for the workspace's settings that the file holds. The
// archived mark lives here and nowhere else that is enforced: every write
// reads it in the transaction it would change, so a write and the archive
// that would refuse it are ordered by the file itself. The other values are
// the file's own copy of what Supabase holds, kept so a change's "before"
// is right when its write runs again on a fresh copy (Supabase has already
// changed by then).
const (
	metaArchivedAt = "workspace.archived_at"
	metaArchivedBy = "workspace.archived_by"
	metaSetting    = "workspace.setting."
)

// Archive is the archived mark: when, and the principal who archived it.
type Archive struct {
	At     time.Time
	By     string // principal id
	ByName string // that principal's name, "" if it is no longer known
}

// Archived returns the archived mark; ok is false when the workspace is not
// archived.
func Archived(ctx context.Context, conn *sql.Conn) (Archive, bool, error) {
	at, ok, err := MetaGet(ctx, conn, metaArchivedAt)
	if err != nil || !ok || at == "" {
		return Archive{}, false, err
	}
	var a Archive
	if a.At, err = ParseTime(at); err != nil {
		return Archive{}, false, err
	}
	if a.By, _, err = MetaGet(ctx, conn, metaArchivedBy); err != nil {
		return Archive{}, false, err
	}
	if a.By != "" {
		p, err := PrincipalByID(ctx, conn, a.By)
		switch {
		case err == nil:
			a.ByName = p.Name
		case obs.CodeOf(err) != obs.NotFound:
			return Archive{}, false, err
		}
	}
	return a, true, nil
}

// SetArchived marks the workspace archived, or clears the mark when at is
// zero.
func SetArchived(ctx context.Context, conn *sql.Conn, at time.Time, by string) error {
	v := ""
	if !at.IsZero() {
		v = FormatTime(at)
	} else {
		by = ""
	}
	if err := MetaSet(ctx, conn, metaArchivedAt, v); err != nil {
		return err
	}
	return MetaSet(ctx, conn, metaArchivedBy, by)
}

// Setting fields the file keeps its own copy of.
const (
	SettingName        = "name"
	SettingSlug        = "slug"
	SettingDescription = "description"
	// SettingDeletion is when deletion was requested, "" when it is not.
	SettingDeletion = "deletion"
	// SettingVisibility is VisibilityPublic or VisibilityPrivate; a file
	// that never recorded it is private.
	SettingVisibility = "visibility"
	// SettingItemsKept is how long finished queue items are kept: "forever"
	// (the default, and what a file that never recorded it means) or "Nd".
	// It is the file's alone; Supabase holds no copy. Issues are never
	// pruned by it.
	SettingItemsKept = "items_kept"
	// SettingDemoExtended is when a demo's one extension was made, by an
	// op in this file; "" or absent when it was not.
	SettingDemoExtended = "demo_extended"
)

// ItemsKeptForever is the items_kept default.
const ItemsKeptForever = "forever"

// ItemsKept returns the items_kept setting, "forever" when never set.
func ItemsKept(ctx context.Context, conn *sql.Conn) (string, error) {
	v, ok, err := WorkspaceSetting(ctx, conn, SettingItemsKept)
	if err != nil || !ok || v == "" {
		return ItemsKeptForever, err
	}
	return v, nil
}

// The two visibilities, as Supabase stores them.
const (
	VisibilityPrivate = "private"
	VisibilityPublic  = "public"
)

// Public reports whether the file's copy of the visibility says public.
// Briefings and the overview warn from it, and a visitor is served only
// while it does.
func Public(ctx context.Context, conn *sql.Conn) (bool, error) {
	v, _, err := WorkspaceSetting(ctx, conn, SettingVisibility)
	return v == VisibilityPublic, err
}

// WorkspaceSetting returns the file's copy of one setting; ok is false when
// the file has never recorded it.
func WorkspaceSetting(ctx context.Context, conn *sql.Conn, field string) (string, bool, error) {
	return MetaGet(ctx, conn, metaSetting+field)
}

// SetWorkspaceSetting records the file's copy of one setting.
func SetWorkspaceSetting(ctx context.Context, conn *sql.Conn, field, value string) error {
	return MetaSet(ctx, conn, metaSetting+field, value)
}

// SettingChanges returns the latest changes to the workspace's settings,
// newest first, up to limit: the settings page's history.
func SettingChanges(ctx context.Context, conn *sql.Conn, limit int) ([]StructureChange, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT id, at, coalesce(principal_id, ''), kind, target, before, after, coalesce(request_id, ''), why
		 FROM v_structure_changes WHERE kind = ? ORDER BY at DESC, id DESC LIMIT ?`, StructWorkspace, limit)
	if err != nil {
		return nil, obs.E(obs.Internal, "list setting changes", err)
	}
	defer rows.Close()
	var out []StructureChange
	for rows.Next() {
		var c StructureChange
		var at string
		if err := rows.Scan(&c.ID, &at, &c.PrincipalID, &c.Kind, &c.Target, &c.Before, &c.After, &c.RequestID, &c.Why); err != nil {
			return nil, obs.E(obs.Internal, "read setting change", err)
		}
		if c.At, err = ParseTime(at); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list setting changes", err)
	}
	return out, nil
}
