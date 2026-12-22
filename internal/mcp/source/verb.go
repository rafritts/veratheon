// Package source is the source verb: lineage and pointers. A bot says what
// an item was made from (other items, pointers, plain text), traces where
// something came from and what was made from it, and puts things that
// live elsewhere on the map as pointers. See ARCHITECTURE.md section 3,
// "Pointers" and "Lineage".
//
// Lineage is best-effort: a source that names nothing is kept as plain
// text and said so, never refused. note op=write sources=[…] stores
// lineage through the same code (internal/lineage).
package source

import "github.com/rafritts/veratheon-tyrant/internal/mcp/verb"

// Verb is the source tool.
var Verb = verb.Verb{
	Name:    "source",
	Summary: "Lineage: what an item was made from, both ways; pointers to things kept elsewhere.",
	Ops:     []verb.Op{declareOp, traceOp, pointOp, unpointOp},
}
