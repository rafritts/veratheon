package store

import "time"

// DeletionGrace is how long a deletion request waits before the workspace is removed.
const DeletionGrace = 30 * 24 * time.Hour

// Workspace status values stored alongside external settings.
const (
	StatusActive   = "active"
	StatusDeleting = "deleting"
)

// Slug availability states returned by WorkspaceSlugStatus.
const (
	SlugFree     = "free"
	SlugSame     = "same"
	SlugTaken    = "taken"
	SlugReserved = "reserved"
)

// WorkspaceSettings holds workspace metadata stored outside the SQLite file.
type WorkspaceSettings struct {
	OrganizationID    string
	OrganizationSlug  string
	OrganizationName  string
	Slug              string
	Name              string
	Description       string
	Status            string
	Visibility        string
	CreatedAt         time.Time
	ArchivedAt        *time.Time
	DeleteRequestedAt *time.Time
	DeletesAt         *time.Time
}

// SettingsChange holds optional fields to update in ChangeWorkspaceSettings.
type SettingsChange struct {
	Name        *string
	Slug        *string
	Description *string
}

// SettingsDiff reports the before and after values of a settings update.
type SettingsDiff struct {
	NameBefore        string
	NameAfter         string
	SlugBefore        string
	SlugAfter         string
	DescriptionBefore string
	DescriptionAfter  string
}
