package watch

import (
	"fmt"

	"github.com/rafritts/veratheon/internal/rules"
	"github.com/rafritts/veratheon/internal/store"
)

// inconsistencies are the places where the structure does not hang
// together, each in one line that says what is wrong.
func inconsistencies(s shape) []string {
	var out []string
	areaByName := map[string]store.Area{}
	for _, a := range s.areas {
		areaByName[a.Name] = a
	}
	var loose []string
	for name, area := range s.tables {
		if area == "" {
			loose = append(loose, name)
		}
	}
	if len(loose) > 0 {
		sortStrings(loose)
		out = append(out, fmt.Sprintf("tables outside every area (%d): %s", len(loose), capJoin(loose, 4)))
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
	return out
}
