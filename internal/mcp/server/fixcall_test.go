package server

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// An unknown argument was once answered with the op's example,
// about another item entirely. The fix is the caller's own call.
func TestFixIsTheCallersOwnCall(t *testing.T) {
	v := verb.Verb{Name: "queue"}
	op := verb.Op{Name: "finish", Args: []verb.Arg{
		{Name: "id", Type: verb.String, Example: "482"},
		{Name: "result", Type: verb.String},
		{Name: "pass", Type: verb.String},
		{Name: "lease", Type: verb.String, Example: "30m"},
	}}
	long := strings.Repeat("word ", 30)
	for _, c := range []struct {
		name    string
		raw     map[string]any
		unknown []string
		bad     string
		want    string
	}{
		{"misspelt renamed", map[string]any{"id": 17.0, "reslut": "Acme done", "pat": "vth_pat_x"}, []string{"reslut"}, "",
			`queue op=finish id=17 result="Acme done"`},
		{"unknown dropped", map[string]any{"id": "i17", "result": "ok", "colour": "red", "request_id": "r1"}, []string{"colour"}, "",
			`queue op=finish id=i17 result=ok request_id=r1`},
		{"misspelt beside the real one dropped", map[string]any{"id": 17.0, "result": "a", "reslut": "b"}, []string{"reslut"}, "",
			`queue op=finish id=17 result=a`},
		{"long value cut", map[string]any{"id": 17.0, "result": long}, nil, "",
			`queue op=finish id=17 result="` + long[:60] + `…"`},
		{"list kept as JSON", map[string]any{"id": 17.0, "pass": []any{"writing", "vetting"}}, nil, "",
			`queue op=finish id=17 pass=["writing","vetting"]`},
		{"bad value replaced", map[string]any{"id": 17.0, "lease": "forever"}, nil, "lease",
			`queue op=finish id=17 lease=30m`},
		{"bad and not sent", map[string]any{"result": "x"}, nil, "id",
			`queue op=finish id=… result=x`},
	} {
		got := fixFromCall(v, op, c.raw, c.unknown, c.bad).String()
		if got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
	if n := badName("argument items item 2: id must be an item"); n != "items" {
		t.Errorf("badName = %q", n)
	}
}
