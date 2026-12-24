// Package library is the workspace administration verb: areas, Rules,
// workspace views, table and area descriptions, table recovery, and
// workspace settings. Every change answers with the status block, can be
// previewed with dry_run=true, and says the call that undoes it.
package library

import (
	"github.com/rafritts/veratheon/internal/mcp/record"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/rules/ruleop"
	"github.com/rafritts/veratheon/internal/storage"
)

// Config is what the verb needs beyond the workspace.
type Config struct {
	// Copies is where retained copies of workspace files are, from which
	// library op=recover brings back a dropped table.
	Copies storage.ObjectStore
	// Settings is where the workspace's name, slug, description, archived
	// copy and deletion are kept, for library op=workspace. Nil: the op
	// reads and changes nothing and says the settings cannot be reached.
	Settings Settings
	// Forget drops this machine's cached account state for a workspace,
	// once its deletion was requested or cancelled.
	Forget func(workspaceID string)
}

// New returns the library verb.
func New(cfg Config) verb.Verb {
	l := &lib{cfg: cfg}
	return verb.Verb{
		Name:    "library",
		Summary: "Organise and configure the workspace: areas, Rules, views, descriptions, table recovery, and workspace settings.",
		Forms: "on= names a place: a folder ending in / (finance/ or finance/reports/), table:<name> (table:sales_leads) or area:<name> (area:sales). " +
			"A table is in the area whose table prefix starts its name; renaming it under another prefix (record op=sql sql=\"ALTER TABLE carriers RENAME TO general_carriers\") moves it there. " +
			"A Convention is a note under library/: every briefing shows it.",
		Ops: []verb.Op{areaOp, ruleop.Op, viewOp, describeOp, record.RecoverOp(cfg.Copies), l.settingsOp()},
	}
}

type lib struct{ cfg Config }

// MaxList is the most entries one view lists; the rest are counted.
const MaxList = 12
