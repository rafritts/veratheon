package library

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

// library op=replace hands a bot's groups, Grants by name and custody to
// another bot and evicts the first; a dry run shows it all and changes
// nothing.
func TestReplace(t *testing.T) {
	s := newScene(t)
	s.ok(s.lib, "area", verb.Args{"name": "ops", "purpose": "Running things."})
	s.ok(s.lib, "group", verb.Args{"name": "crew", "purpose": "Operators."})
	s.ok(s.lib, "join", verb.Args{"who": "@ops-bot", "group": "crew"})
	s.ok(s.lib, "grant", verb.Args{"who": "@crew", "level": "read", "on": "area ops"})
	s.ok(s.lib, "grant", verb.Args{"who": "@ops-bot", "level": "write", "on": "ops/"})
	s.ok(s.lib, "custody", verb.Args{"on": "ops/", "to": "@ops-bot"})

	puts := s.Store.Count(memstore.OpPut)
	dry := s.ok(s.lib, "replace", verb.Args{"bot": "@ops-bot", "with": "@sales-bot", "dry_run": true})
	has(t, dry.Render(), "sales-bot took its place: joined 1 group (crew)",
		"1 Grant by name made to it (write on ops/)", "custody of 1 thing (folder ops/)", "ops-bot evicted")
	if s.holds("sales-bot", grants.Write, grants.Item("ops/x")) || s.Store.Count(memstore.OpPut) != puts {
		t.Fatal("a dry run changed something")
	}

	a := s.ok(s.lib, "replace", verb.Args{"bot": "@ops-bot", "with": "@sales-bot"})
	has(t, a.Render(), "did:        library replace  ops-bot with sales-bot", "undo:")
	if !s.holds("sales-bot", grants.Manage, grants.Item("ops/x")) || !s.holds("sales-bot", grants.Read, grants.Area("ops")) {
		t.Fatal("sales-bot did not get ops-bot's place")
	}
	verbtest.Want(t, s.Do(s.A, s.ops, s.v, "view", nil), obs.Evicted)

	verbtest.Want(t, s.do(s.lib, "replace", verb.Args{"bot": "@keeper", "with": "@sales-bot"}), obs.RankRequired)
	verbtest.Want(t, s.do(s.lib, "replace", verb.Args{"bot": "@sales-bot", "with": "@ops-bot"}), obs.NotFound)
	verbtest.Want(t, s.do(s.lib, "replace", verb.Args{"bot": "@sales-bot", "with": "@keeper"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.lib, "replace", verb.Args{"bot": "@sales-bot", "with": "@sales-bot"}), obs.BadRequest)
}
