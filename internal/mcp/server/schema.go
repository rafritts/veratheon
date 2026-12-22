package server

import (
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// helpOp is answered by the door for every verb; no verb declares it.
const helpOp = "help"

// helpAbout is op=help's one argument: the op to explain in full. It is
// not in the schema: the server instructions name it with op=help, and
// the door reads it before any argument is checked.
const helpAbout = "about"

// description is the tool's entry in the tool list: the verb's one-line
// summary. It costs context in every session; the ops are in the schema's
// op enum, and what each takes is in op=help, which the server
// instructions name once for every verb.
func description(v verb.Verb) string { return v.Summary }

func opNames(v verb.Verb) []string {
	out := make([]string, len(v.Ops))
	for i, o := range v.Ops {
		out[i] = o.Name
	}
	return out
}

// inputSchema is generated from the verb's ops and verb.Universal, so the
// tool list can never drift from what Build accepts. Arguments of every op
// are merged into one object with a name and a type only: what each means,
// and which op takes it, is in op=help, and a refusal names the right
// argument when one is wrong. Unknown properties are not forbidden here:
// the door refuses them itself, with the nearest names, which a schema
// validator would not say.
func inputSchema(v verb.Verb) map[string]any {
	props := map[string]any{}
	props["op"] = map[string]any{"type": "string", "enum": append(opNames(v), helpOp)}
	add := func(name string, t verb.ArgType) {
		if _, ok := props[name]; ok {
			return
		}
		p := map[string]any{"type": string(t)}
		if t == verb.List {
			p["items"] = map[string]any{}
		}
		props[name] = p
	}
	for _, o := range v.Ops {
		for _, a := range o.Args {
			add(a.Name, a.Type)
		}
	}
	for _, a := range verb.Universal {
		add(a.Name, a.Type)
	}
	s := map[string]any{"type": "object", "properties": props}
	if v.DefaultOp == "" {
		s["required"] = []string{"op"}
	}
	return s
}
