// Package library is the librarian's verb: areas, groups, Grants, custody,
// one-time codes for working bots and guests, eviction, and the views that
// show how the workspace is organised. Only the librarian and above call
// it; the Chief of Staff's calls are recorded as overrides. Every change
// answers with the status block, can be previewed with dry_run=true, and
// says the call that undoes it. See VERATHEON_APP.md section 5, "Custody,
// groups and Grants", "Previewing administration".
package library

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/record"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/rules/ruleop"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

// Recorder records a new one-time code in Supabase, where it is looked up
// when redeemed: supabase.Client.
type Recorder interface {
	RecordCode(ctx context.Context, codeHash, workspaceID string) (time.Time, error)
}

// Config is what the verb needs beyond the workspace.
type Config struct {
	Codes  Recorder
	MCPURL string // put in the message pasted to a new agent
	// Copies is where retained copies of workspace files are, from which
	// library op=recover brings back a dropped table.
	Copies storage.ObjectStore
	// Settings is where the workspace's name, slug, description, archived
	// copy and deletion are kept, for library op=workspace. Nil: the op
	// reads and changes nothing and says the settings cannot be reached.
	Settings Settings
	// Forget drops this machine's cached account state for a workspace,
	// once its deletion was requested or cancelled (plans.Book.Forget).
	Forget func(workspaceID string)
	// Demos extends a demo workspace's time, for library op=workspace
	// extend=true: supabase.Client. Nil: no demo can be extended here.
	Demos DemoExtender
}

// rank is the lowest rank that calls library.
const rank = "librarian"

// New returns the library verb.
func New(cfg Config) verb.Verb {
	l := &lib{cfg: cfg}
	return verb.Verb{
		Name:    "library",
		Summary: "Run the workspace (librarian and above): areas, groups, Grants, custody, Rules, codes, settings.",
		Forms: "on= names a place: a folder ending in / (finance/ or finance/reports/), table <name> (table sales_leads) or area <name> (area sales). " +
			"A table is in the area whose table prefix starts its name; renaming it under another prefix (record op=sql sql=\"ALTER TABLE carriers RENAME TO general_carriers\") moves it there. " +
			"A Convention is a note under library/: every briefing shows it.",
		Ops: []verb.Op{areaOp, groupOp, joinOp, leaveOp, grantOp, revokeOp, custodyOp, ruleop.Op, l.codeOp(), evictOp, replaceOp, viewOp, describeOp, record.RecoverOp(cfg.Copies), l.settingsOp()},
	}
}

type lib struct{ cfg Config }

// MaxList is the most entries one view lists; the rest are counted.
const MaxList = 12
