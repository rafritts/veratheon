package library

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rafritts/veratheon/internal/limits"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// Settings stores workspace metadata outside its SQLite file. Every change
// is idempotent because the op that makes it may retry on a fresh copy.
type Settings interface {
	WorkspaceSettings(ctx context.Context, workspaceID string) (store.WorkspaceSettings, error)
	WorkspaceSlugStatus(ctx context.Context, workspaceID, slug string) (string, error)
	ChangeWorkspaceSettings(ctx context.Context, workspaceID string, c store.SettingsChange) (store.SettingsDiff, error)
	SetWorkspaceArchived(ctx context.Context, workspaceID string, archived bool) (*time.Time, error)
	RequestWorkspaceDeletion(ctx context.Context, workspaceID, confirmSlug string) (time.Time, error)
	CancelWorkspaceDeletion(ctx context.Context, workspaceID string) (string, error)
}

// settingsOp is library op=workspace: read or change the workspace's own
// settings, archive or restore it, request or cancel its deletion, or set
// finished work-queue item retention.
func (l *lib) settingsOp() verb.Op {
	return verb.Op{
		Name:    "workspace",
		Summary: "This workspace's settings: alone, read them; name=, description= or slug= changes them; items_kept=forever|<N>d sets finished queue-item retention; archive=true|false archives or restores it; delete=true confirm=<slug> requests deletion (30 days), delete=false cancels it.",
		Args: []verb.Arg{
			{Name: "name", Type: verb.String, Summary: "A new name: one line of 1 to 100 characters.", Example: "Finance team"},
			{Name: "description", Type: verb.String, Summary: "A new description: one line of at most 300 characters; empty clears it.", Example: "Invoices, budgets and the monthly close."},
			{Name: "slug", Type: verb.String, Summary: "A new slug, the workspace's address: 3 to 40 lower case letters, digits and single hyphens. The old address stops working.", Example: "finance"},
			{Name: "archive", Type: verb.Boolean, Summary: "true archives the workspace: everything can be read, nothing changed. false brings it back."},
			{Name: "delete", Type: verb.Boolean, Summary: "true asks for the workspace to be deleted after 30 days (with confirm=<slug>). false cancels that."},
			{Name: "items_kept", Type: verb.String, Summary: "How long finished work-queue items are kept: forever (the default) or a number of days such as 90d. Issues are never pruned.", Example: "forever"},
			{Name: "confirm", Type: verb.String, Summary: "With delete=true: the workspace's slug, typed back.", Example: "finance"},
		},
		Example: []string{"description", "Invoices, budgets and the monthly close."},
		Build: func(args verb.Args) (verb.Work, error) {
			a, err := parseSettings(args)
			if err != nil {
				return verb.Work{}, err
			}
			w := verb.Work{Target: "workspace " + a.target()}
			switch {
			case a.read():
				// The settings are read even while deletion is requested, so the
				// caller can see why it is refused and how the workspace is kept.
				w.WhileDeleting = true
				w.Run = func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) { return l.readSettings(ctx, tx) }
			case a.archiveSent:
				w.Mutates, w.WhileArchived = true, !a.archive
				w.Run = func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
					return l.setArchived(ctx, tx, a.archive)
				}
			case a.itemsKept != "":
				w.Mutates = true
				w.Run = func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
					return setItemsKept(ctx, tx, a.itemsKept)
				}
			case a.deleteSent:
				w.Mutates, w.WhileArchived, w.WhileDeleting = true, true, true
				w.Run = func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) { return l.setDeletion(ctx, tx, a) }
			default:
				w.Mutates = true
				w.Run = func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
					return l.changeSettings(ctx, tx, a)
				}
			}
			return w, nil
		},
	}
}

// settingsArgs is one call of library op=workspace, checked.
type settingsArgs struct {
	name, slug, description *string
	archive, archiveSent    bool
	del, deleteSent         bool
	itemsKept               string // "" when not sent
	confirm                 string
}

func (a settingsArgs) read() bool {
	return a.name == nil && a.slug == nil && a.description == nil && !a.archiveSent && !a.deleteSent && a.itemsKept == ""
}

// target names what the call is about, for the audit trail: the settings
// it touches, never their values.
func (a settingsArgs) target() string {
	var parts []string
	for _, p := range []struct {
		set  bool
		name string
	}{{a.name != nil, "name"}, {a.slug != nil, "slug"}, {a.description != nil, "description"}, {a.archiveSent, "archived"}, {a.deleteSent, "deletion"}, {a.itemsKept != "", "items_kept"}} {
		if p.set {
			parts = append(parts, p.name)
		}
	}
	if len(parts) == 0 {
		return "settings"
	}
	return strings.Join(parts, ", ")
}

func parseSettings(args verb.Args) (settingsArgs, error) {
	var a settingsArgs
	str := func(name string) (*string, error) {
		if !args.Has(name) {
			return nil, nil
		}
		s, err := args.String(name)
		if err != nil {
			return nil, err
		}
		s = strings.TrimSpace(s)
		return &s, nil
	}
	var err error
	if a.name, err = str("name"); err != nil {
		return a, err
	}
	if a.slug, err = str("slug"); err != nil {
		return a, err
	}
	if a.description, err = str("description"); err != nil {
		return a, err
	}
	c, err := str("confirm")
	if err != nil {
		return a, err
	}
	kept, err := str("items_kept")
	if err != nil {
		return a, err
	}
	if kept != nil {
		if a.itemsKept, err = ParseItemsKept(*kept); err != nil {
			return a, err
		}
		if a.name != nil || a.slug != nil || a.description != nil || args.Has("archive") || args.Has("delete") || c != nil {
			return a, obs.E(obs.BadRequest, "argument items_kept is sent alone", nil)
		}
	}
	a.archiveSent, a.deleteSent = args.Has("archive"), args.Has("delete")
	if a.archive, err = args.Bool("archive"); err != nil {
		return a, err
	}
	if a.del, err = args.Bool("delete"); err != nil {
		return a, err
	}
	if a.name != nil {
		if n := utf8.RuneCountInString(*a.name); n == 0 || n > limits.WorkspaceNameChars || strings.ContainsAny(*a.name, "\r\n") {
			return a, obs.Ef(obs.BadRequest, nil, "argument name must be one line of 1 to %d characters", limits.WorkspaceNameChars)
		}
	}
	if a.description != nil {
		if utf8.RuneCountInString(*a.description) > limits.WorkspaceDescriptionChars || strings.ContainsAny(*a.description, "\r\n") {
			return a, obs.Ef(obs.BadRequest, nil, "argument description must be one line of at most %d characters", limits.WorkspaceDescriptionChars)
		}
	}
	if a.slug != nil {
		s := strings.ToLower(*a.slug)
		if !wellFormedSlug(s) {
			return a, obs.E(obs.BadRequest, "argument slug must be 3 to 40 lower case letters, digits and single hyphens, such as finance-team", nil)
		}
		a.slug = &s
	}
	changes := a.name != nil || a.slug != nil || a.description != nil
	switch {
	case a.archiveSent && (changes || a.deleteSent):
		return a, obs.E(obs.BadRequest, "argument archive is sent alone: archive, then change the settings in another call", nil)
	case a.deleteSent && changes:
		return a, obs.E(obs.BadRequest, "argument delete is sent alone, with confirm when it is true", nil)
	case c != nil && !(a.deleteSent && a.del):
		return a, obs.E(obs.BadRequest, "argument confirm goes only with delete=true", nil)
	case a.deleteSent && a.del && (c == nil || *c == ""):
		return a, obs.E(obs.BadRequest, "argument delete=true requires confirm=<workspace slug>", nil)
	}
	if c != nil {
		a.confirm = *c
	}
	return a, nil
}

// wellFormedSlug checks the slug format: 3 to 40 lower case letters, digits
// and single hyphens; reserved words are checked by the settings store.
func wellFormedSlug(s string) bool {
	if len(s) < 3 || len(s) > 40 || s[0] == '-' || s[len(s)-1] == '-' || strings.Contains(s, "--") {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// errNoSettings is the error when no external settings store is configured.
var errNoSettings = obs.E(obs.AccountsUnreachable, "library: no settings store configured", nil)
