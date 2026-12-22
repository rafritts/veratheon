package library

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Settings is where the workspace's settings are kept, outside its file:
// supabase.Client. Every change here is idempotent, because the op that
// makes it can run again on a fresh copy of the file before it is saved.
type Settings interface {
	WorkspaceSettings(ctx context.Context, workspaceID string) (supabase.Settings, error)
	WorkspaceSlugStatus(ctx context.Context, workspaceID, slug string) (string, error)
	ChangeWorkspaceSettings(ctx context.Context, workspaceID string, c supabase.SettingsChange) (supabase.SettingsDiff, error)
	SetWorkspaceArchived(ctx context.Context, workspaceID string, archived bool) (*time.Time, error)
	RequestWorkspaceDeletion(ctx context.Context, workspaceID, confirmSlug string) (time.Time, error)
	CancelWorkspaceDeletion(ctx context.Context, workspaceID string) (string, error)
	SetWorkspaceVisibility(ctx context.Context, workspaceID, visibility, confirmSlug string) (string, error)
}

// settingsOp is library op=workspace: the workspace's own settings. Any bot
// reads them; the librarian and above change the name and description;
// the Chief of Staff and the human change the slug, make the workspace
// private, archive it and bring it back, and cancel its deletion. Only the
// human makes it public or asks for its deletion: a bot asking leaves a
// desk request for the human (workspace_human.go). The rank is checked per
// call in Run, since reading needs none.
func (l *lib) settingsOp() verb.Op {
	return verb.Op{
		Name:    "workspace",
		Summary: "This workspace's settings: alone, read them (any bot); name= or description= changes them (librarian and up); items_kept=forever|<N>d (librarian and up); slug=, visibility=private, archive=true|false, delete=false, extend=true (a demo) are the Chief of Staff's. visibility=public and delete=true are the human's alone, on the website: a bot sending them leaves a desk request for the human.",
		Args: []verb.Arg{
			{Name: "name", Type: verb.String, Summary: "A new name: one line of 1 to 100 characters.", Example: "Finance team"},
			{Name: "description", Type: verb.String, Summary: "A new description: one line of at most 300 characters; empty clears it.", Example: "Invoices, budgets and the monthly close."},
			{Name: "slug", Type: verb.String, Summary: "A new slug, the workspace's address: 3 to 40 lower case letters, digits and single hyphens. The old address stops working.", Example: "finance"},
			{Name: "archive", Type: verb.Boolean, Summary: "true archives the workspace: everything can be read, nothing changed. false brings it back."},
			{Name: "delete", Type: verb.Boolean, Summary: "true asks for the workspace to be deleted after 30 days: the human's alone, so a bot's call leaves a desk request for the human. false cancels that."},
			{Name: "visibility", Type: verb.String, Summary: "public lets anyone on the internet read the workspace's notes, docs, tables and Conventions on the website: the human's alone, so a bot's call leaves a desk request for the human. private, the default, keeps it to its members.", Example: "private"},
			{Name: "extend", Type: verb.Boolean, Summary: "true, in a demo workspace: extend the demo once, by 15 minutes (the Chief of Staff's)."},
			{Name: "items_kept", Type: verb.String, Summary: "How long finished work-queue items are kept: forever (the default) or a number of days such as 90d. Issues are never pruned.", Example: "forever"},
			{Name: "confirm", Type: verb.String, Summary: "With delete=true or visibility=public, from the human: the workspace's slug, typed back. A bot need not send it.", Example: "finance"},
		},
		Example: []string{"description", "Invoices, budgets and the monthly close.", "why", "the human asked for it"},
		Build: func(args verb.Args) (verb.Work, error) {
			a, err := parseSettings(args)
			if err != nil {
				return verb.Work{}, err
			}
			w := verb.Work{Target: "workspace " + a.target()}
			switch {
			case a.read():
				// The settings are read even while deletion is requested, so a
				// bot can see why it is refused and how the workspace is kept.
				w.WhileDeleting = true
				w.Run = func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) { return l.readSettings(ctx, tx) }
			case a.archiveSent:
				w.Mutates, w.WhileArchived = true, !a.archive
				w.Run = func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
					return l.setArchived(ctx, tx, a.archive)
				}
			case a.visibility != "":
				w.Mutates = true
				w.Run = func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) { return l.setVisibility(ctx, tx, a) }
			case a.extend:
				w.Mutates = true
				w.Run = func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) { return l.extendDemo(ctx, tx) }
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
	visibility              string // "" when not sent
	itemsKept               string // "" when not sent
	extend                  bool
	confirm                 string
}

func (a settingsArgs) read() bool {
	return a.name == nil && a.slug == nil && a.description == nil && !a.archiveSent && !a.deleteSent && a.visibility == "" && a.itemsKept == "" && !a.extend
}

// target names what the call is about, for the audit trail: the settings
// it touches, never their values.
func (a settingsArgs) target() string {
	var parts []string
	for _, p := range []struct {
		set  bool
		name string
	}{{a.name != nil, "name"}, {a.slug != nil, "slug"}, {a.description != nil, "description"}, {a.archiveSent, "archived"}, {a.deleteSent, "deletion"}, {a.visibility != "", "visibility"}, {a.itemsKept != "", "items_kept"}, {a.extend, "demo"}} {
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
	vis, err := str("visibility")
	if err != nil {
		return a, err
	}
	if vis != nil {
		a.visibility = strings.ToLower(*vis)
		if a.visibility != store.VisibilityPublic && a.visibility != store.VisibilityPrivate {
			return a, obs.E(obs.BadRequest, "argument visibility must be public or private", nil)
		}
	}
	kept, err := str("items_kept")
	if err != nil {
		return a, err
	}
	if kept != nil {
		if a.itemsKept, err = ParseItemsKept(*kept); err != nil {
			return a, err
		}
		if vis != nil || a.name != nil || a.slug != nil || a.description != nil || args.Has("archive") || args.Has("delete") || c != nil {
			return a, obs.E(obs.BadRequest, "argument items_kept is sent alone", nil)
		}
	}
	if args.Has("extend") {
		if a.extend, err = args.Bool("extend"); err != nil {
			return a, err
		}
		if !a.extend {
			return a, obs.E(obs.BadRequest, "argument extend takes only true: a demo is extended, never shortened", nil)
		}
		for _, other := range []string{"name", "description", "slug", "archive", "delete", "visibility", "items_kept", "confirm"} {
			if args.Has(other) {
				return a, obs.E(obs.BadRequest, "argument extend is sent alone", nil)
			}
		}
		return a, nil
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
	public := a.visibility == store.VisibilityPublic
	switch {
	case a.archiveSent && (changes || a.deleteSent || a.visibility != ""):
		return a, obs.E(obs.BadRequest, "argument archive is sent alone: archive, then change the settings in another call", nil)
	case a.deleteSent && (changes || a.visibility != ""):
		return a, obs.E(obs.BadRequest, "argument delete is sent alone, with confirm when it is true", nil)
	case a.visibility != "" && changes:
		return a, obs.E(obs.BadRequest, "argument visibility is sent alone, with confirm when it is public", nil)
	case c != nil && !(a.deleteSent && a.del) && !public:
		return a, obs.E(obs.BadRequest, "argument confirm goes only with delete=true or visibility=public", nil)
	}
	if c != nil {
		a.confirm = *c
	}
	return a, nil
}

// wellFormedSlug is Supabase's form for a slug; reserved words are
// Supabase's to refuse (workspace_slug_status).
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

// Who may change which setting. Veratheon support (rank human) may change
// the name and description, never the rest.
const (
	nameRank = "librarian"
	ownRank  = "chief_of_staff"
)

// mayChange refuses a caller below rank, and support for what is the
// owner's alone, naming the rank and the route to whoever can.
func mayChange(tx *workspace.Tx, rank, what string, ownersOnly bool) *answer.Refusal {
	if ownersOnly && tx.Caller.Kind == store.KindSupport {
		return &answer.Refusal{Code: obs.NotForSupport, Missing: "the workspace's owner, for library op=workspace " + what}
	}
	if verb.RankOrder(string(tx.Caller.Rank)) >= verb.RankOrder(rank) {
		return nil
	}
	who := "the librarian, the Chief of Staff or the human"
	if rank == ownRank {
		who = "the Chief of Staff or the human"
	}
	fix := answer.C("desk", "file", "ask", "Please change this workspace's "+what+" to …", "why", "…")
	return &answer.Refusal{Code: obs.RankRequired, Missing: "rank " + rank + " or above, for library op=workspace " + what,
		Why: "The workspace's " + what + " is changed by " + who + ". Nothing was changed. Ask on the desk.", Fix: &fix}
}

// settingsUnreachable is the refusal when this machine has no way to the
// settings: a harness without Supabase.
var errNoSettings = obs.E(obs.AccountsUnreachable, "library: no settings store configured", nil)
