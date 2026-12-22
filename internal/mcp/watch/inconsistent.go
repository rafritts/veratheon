package watch

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// seededFolders have no named custodian from the start, by design: the
// librarian answers for them (VERATHEON_APP.md section 9).
var seededFolders = map[string]bool{"general/": true, "home/": true, "guests/": true, store.FolderIssue: true, store.FolderQueue: true}

// standIns are the places with no custodian named, which whoever stands in
// answers for: the librarian, or, with none, the Chief of Staff or the
// human. That is how a workspace starts and how the guide says it may go
// on, so it is said as a fact, never as an inconsistency.
func standIns(s shape) []string {
	var out []string
	for _, c := range s.custody {
		if c.Custodian == "" && !seededFolders[c.Target] {
			what := c.Target
			if c.Kind == "table" {
				what = "table " + c.Target
			}
			out = append(out, what)
		}
	}
	return out
}

// inconsistencies are the places where the structure does not hang
// together, each in one line that says what to do.
func inconsistencies(ctx context.Context, tx *workspace.Tx, people *roster.People, s shape) ([]string, error) {
	var out []string
	areaByName := map[string]store.Area{}
	for _, a := range s.areas {
		areaByName[a.Name] = a
	}
	var gone []string
	for _, c := range s.custody {
		if p, ok := byID(people, c.Custodian); ok && c.Custodian != "" && p.Evicted {
			gone = append(gone, c.Target+" (custodian "+p.Name+" is evicted)")
		}
	}
	if len(gone) > 0 {
		out = append(out, fmt.Sprintf("custodian evicted (%d): %s; answering for them now: %s · library op=custody on=<folder/> to=@bot", len(gone), capJoin(gone, 4), people.Custodian(tx, "")))
	}
	for _, g := range s.grants {
		subject := "group " + g.Group
		gone := ""
		if g.PrincipalID != "" {
			p, ok := byID(people, g.PrincipalID)
			subject = "bot " + people.Name(g.PrincipalID)
			if !ok || p.Evicted {
				gone = "is to an evicted bot"
			}
		}
		switch g.OnKind {
		case "area":
			if a, ok := areaByName[g.Target]; !ok {
				gone = "is on an area that does not exist"
			} else if a.Archived {
				gone = "is on an archived area, so it covers nothing"
			}
		case "table":
			if ok, err := store.TableExists(ctx, tx.Conn, g.Target); err != nil {
				return nil, err
			} else if !ok {
				gone = "is on a table that is no longer in the file"
			}
		}
		if gone != "" {
			out = append(out, fmt.Sprintf("Grant %s %s on %s %s · library op=revoke", subject, g.Level, grantOn(g), gone))
		}
	}
	for _, g := range s.groups {
		if g.Builtin {
			continue
		}
		n, err := groupSize(ctx, tx, people, g.Name)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			out = append(out, fmt.Sprintf("group %s has no active members%s · library op=join or library op=group", g.Name, grantsNote(s.grantsTo(g.Name))))
		}
	}
	var loose []string
	for name, area := range s.tables {
		if area == "" {
			loose = append(loose, name)
		}
	}
	if len(loose) > 0 {
		sortStrings(loose)
		out = append(out, fmt.Sprintf("tables outside every area (%d): %s · no area Grant reaches them", len(loose), capJoin(loose, 4)))
	}
	for _, r := range s.rules {
		switch r.On.Kind {
		case rules.OnArea:
			if a, ok := areaByName[r.On.Name]; !ok || a.Archived {
				out = append(out, fmt.Sprintf("Rule %d is on area %s, which is archived or gone", r.ID, r.On.Name))
			}
		case rules.OnTable:
			if _, ok := s.tables[r.On.Name]; !ok {
				out = append(out, fmt.Sprintf("Rule %d is on table %s, which is not registered", r.ID, r.On.Name))
			}
		}
	}
	for _, a := range s.areas {
		if !a.Archived && !hasCustodyRow(s.custody, a.Folder) && a.Name != store.AreaHome && a.Name != store.AreaGuests && !strings.HasPrefix(a.Folder, "home/") {
			out = append(out, fmt.Sprintf("area %s has no custody row for %s, so the custodian above it answers · library op=custody", a.Name, a.Folder))
		}
	}
	return out, nil
}

func grantsNote(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" but %s", count(int64(n), "Grant"))
}

func hasCustodyRow(cs []store.Custody, folder string) bool {
	for _, c := range cs {
		if c.Kind == "folder" && c.Target == folder {
			return true
		}
	}
	return false
}
