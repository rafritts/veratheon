package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/doc"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// argsOf turns an example call back into what a bot would send: numbers,
// booleans, lists and objects in their JSON types.
func argsOf(t *testing.T, o verb.Op, pairs map[string]string) verb.Args {
	t.Helper()
	types := map[string]verb.ArgType{}
	for _, a := range o.Args {
		types[a.Name] = a.Type
	}
	out := verb.Args{}
	for k, v := range pairs {
		if k == "op" {
			continue
		}
		switch types[k] {
		case verb.Integer, verb.Boolean, verb.List, verb.Object:
			var x any
			if err := json.Unmarshal([]byte(v), &x); err != nil {
				t.Errorf("op=%s: example value of %s is not JSON: %q", o.Name, k, v)
				continue
			}
			out[k] = x
		default:
			out[k] = v
		}
	}
	return out
}

// Every example op=help prints is a complete call that the op accepts,
// with real values, never a <placeholder>: a bot sent help's example of
// record op=sql as it stood, with no SQL in it, and was refused.
func TestEveryExampleIsAValidCall(t *testing.T) {
	s, err := identity.NewPATSigner([]byte("examples only; this signer signs nothing"))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range Verbs(s, library.Config{}, doc.Config{}) {
		for _, o := range v.Ops {
			c := verb.Example(v, o)
			for _, a := range c.Args {
				if strings.HasPrefix(a.Value, "<") && strings.HasSuffix(a.Value, ">") {
					t.Errorf("%s op=%s: the example has a placeholder for %s: %s", v.Name, o.Name, a.Name, c)
				}
			}
			if o.Build == nil {
				continue
			}
			if _, err := o.Build(argsOf(t, o, c.Arguments())); err != nil {
				t.Errorf("%s op=%s: the example %s is refused: %v", v.Name, o.Name, c, err)
			}
		}
	}
}
