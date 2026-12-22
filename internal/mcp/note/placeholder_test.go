package note

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// A Chief of Staff writing template text, "name it as #id", was told
// "1 not found (#id)" and reworded twice. A placeholder that
// names nothing is not reported; a real miss beside it still is.
func TestAPlaceholderReferenceIsNotReportedAsNotFound(t *testing.T) {
	e := newEnv(t)
	e.ok(e.finance, "write", verb.Args{"path": "general/q3-summary", "body": "x"})
	text := e.ok(e.sales, "write", verb.Args{
		"path": "general/naming",
		"body": "Name each issue for its row, as #id or #N or #ID or #n, and cite #general/q3-summary, not #general/q3-sumary.",
	}).Render()
	has(t, text, "references: #general/q3-summary found, 1 not found (#general/q3-sumary; nearest: #general/q3-summary)")
	hasNot(t, text, "#id", "#N", "#ID", "#n ")
	// Only placeholders: nothing to report.
	only := e.ok(e.sales, "write", verb.Args{"path": "general/template", "body": "Title: Malformed phone: <name> (#id)."}).Render()
	hasNot(t, only, "not found", "references:")
}
