// Package find is the find verb: one call searches everything a bot may
// read (notes, Conventions, docs, tables and the rows in them, pointers,
// bots, groups, comments and its own desk requests) for when it does not
// know where something is. look shows a place or a thing; find finds it.
//
// The index is kept current inside the same transaction as every write
// (triggers for items, record's keep step for rows), so a hit is never
// stale. A query is read forgivingly (a sentence, stop-words, a misspelling,
// part of a name) and the answer says how it was read. Only what the caller
// may read is shown; what it may not is counted, never named.
package find

import "github.com/rafritts/veratheon-tyrant/internal/mcp/verb"

// Verb is the find tool.
var Verb = verb.Verb{
	Name:      "find",
	Summary:   "Find what you may read, by words or a sentence: find q=words.",
	DefaultOp: "search",
	Ops:       []verb.Op{searchOp},
	Forms: `How find reads q: every word that is not a stop-word counts, and hits holding more of them come first, so a sentence works.
"quoted words" match as a phrase, exactly. A long word also matches its other endings (invoice finds invoices, invoicing); ab* matches every word that begins ab.
A word that matches nothing is looked for inside names (outage-21, FINAL_v5) and then as a misspelling; the answer says which.
Examples:
  find q="refund annual plans"
  find q="who is on call this week"
  find q=216 kind=note
  find q="\"Status: current\"" under=runbooks/security/
  find q=p212@example.com kind=row
  find q=escalation author=@juno changed=true
  find kind=doc under=reference/contracts/
  find q=naming area=library
  find q=outage since=7d sort=recent`,
}
