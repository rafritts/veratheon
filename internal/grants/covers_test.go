package grants

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func TestCovers(t *testing.T) {
	areas := map[string]store.Area{
		"ops": {Name: "ops", Folder: "ops/", TablePrefix: "ops_"},
		"old": {Name: "old", Folder: "old/", Archived: true},
	}
	cases := []struct {
		name string
		g    store.Grant
		t    Target
		want bool
	}{
		{"folder covers an item under it", store.Grant{OnKind: "folder", Target: "ops/"}, Item("ops/a/b"), true},
		{"folder does not cover a sibling", store.Grant{OnKind: "folder", Target: "ops/"}, Item("opsx/a"), false},
		{"table covers itself only", store.Grant{OnKind: "table", Target: "ops_x"}, Table("ops_y"), false},
		{"area covers its tables", store.Grant{OnKind: "area", Target: "ops"}, Table("ops_y"), true},
		{"area covers its folder", store.Grant{OnKind: "area", Target: "ops"}, Folder("ops/runbooks"), true},
		{"an archived area covers nothing", store.Grant{OnKind: "area", Target: "old"}, Item("old/a"), false},
	}
	for _, c := range cases {
		if got := Covers(c.g, c.t, areas); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}
