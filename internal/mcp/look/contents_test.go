package look

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// An area's view lists its notes, docs and tables, each by a name look
// takes back, with the open comments on what is in it.
func TestAnAreaListsNotesDocsAndTables(t *testing.T) {
	s := newScene(t)
	withDocAndTable(s)
	verbtest.Want(t, s.Do(s.A, s.finance, comment.Verb, "add", verb.Args{"on": "#fin_leads/42", "body": "Is this a duplicate?"}), obs.OK)
	verbtest.Want(t, s.Do(s.A, s.finance, comment.Verb, "add", verb.Args{"on": "finance/q3.pdf", "body": "Old figures."}), obs.OK)

	a := s.look(s.sales, "show", verb.Args{"at": "finance/"})
	text := a.Render()
	has(t, text, "1 note, 1 doc, 1 table you can read", "finance/q3.pdf", "doc · v1 · application/pdf", "#fin_leads", "table · 1 row",
		"comments: 2 open · comment op=list on=finance", "doc op=list folder=finance/")
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !(strings.HasPrefix(f[0], "finance/") || strings.HasPrefix(f[0], "#")) || f[0] == "finance/" {
			continue
		}
		verbtest.Want(t, s.look(s.sales, "show", verb.Args{"at": f[0]}), obs.OK)
	}
	has(t, s.look(s.sales, "show", verb.Args{"at": "fin_leads"}).Render(), "look: #fin_leads  (table)", "comments: 1 open · comment op=list on=#fin_leads")
	has(t, s.look(s.sales, "show", verb.Args{"at": "finance/q3.pdf"}).Render(), "comments: 1 open · comment op=list on=finance/q3.pdf")
	// Closed is never shown as empty: "nothing filed here yet" read as
	// empty to a bot holding no Grant there.
	closed := s.look(s.guest, "show", verb.Args{"at": "finance/"}).Render()
	has(t, closed, "you hold no Grant to read finance/: 1 note, 1 doc, 1 table here are closed to you",
		`fill in: desk op=file ask="I need the Grant for read on area finance" want="read on area finance" why=…  (replace each … or <…> first)`)
	if strings.Contains(closed, "nothing filed here yet") {
		t.Errorf("a closed folder reads as empty:\n%s", closed)
	}
	has(t, s.look(s.sales, "show", verb.Args{}).Render(), "area finance · 1 note, 1 doc, 1 table")
}
