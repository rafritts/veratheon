package verb

import "github.com/rafritts/veratheon-tyrant/internal/mcp/answer"

// exampleValues are valid values for arguments that mean the same thing
// wherever they appear, so each op need not repeat them. An argument whose
// meaning differs by op carries its own Arg.Example.
var exampleValues = map[string]string{
	"code":     "A2B3-C4D5",
	"path":     "general/plan",
	"table":    "general_leads",
	"body":     "# Plan\nShip on Friday.",
	"based_on": "1",
	"version":  "1",
	"size":     "2048",
	"bytes":    "aGVsbG8=",
	"name":     "sales",
	"purpose":  "Leads and deals.",
	"who":      "@sales-bot",
	"level":    "read",
	"on":       "area sales",
	"group":    "sellers",
	"to":       "@sales-bot",
	"id":       "c1",
	"note":     "Done: the totals are fixed.",
	"q":        "invoice totals",
	"handle":   "q3-leads",
	"at":       "general/plan",
	"ref":      "#general/plan",
	"bot":      "@sales-bot",
	"item":     "general/plan",
}

// Example is the op's example call: its Example when set, else each
// required argument with its example value. A required argument with no
// example shows <name>, which the registry's test refuses.
func Example(v Verb, o Op) answer.Call {
	if len(o.Example) > 0 {
		return answer.C(v.Name, o.Name, o.Example...)
	}
	c := answer.Call{Verb: v.Name, Op: o.Name}
	for _, a := range o.Args {
		if a.Required {
			c.Args = append(c.Args, answer.Arg{Name: a.Name, Value: ExampleValue(a)})
		}
	}
	return c
}

// ExampleValue is a valid value for the argument.
func ExampleValue(a Arg) string {
	if a.Example != "" {
		return a.Example
	}
	if v, ok := exampleValues[a.Name]; ok {
		return v
	}
	return "<" + a.Name + ">"
}
