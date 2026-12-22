package comment

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/refs"
)

// A comment that refers to a row its writer cannot see now is warned, as
// a note write is, and the row is not counted ok: a reference to a row
// that did not exist was once reported as found.
func TestRefsFindingWarnsOfAbsentRows(t *testing.T) {
	found := []refs.Target{{Ref: refs.Ref{Sigil: '#', Name: "fin_leads/42"}, What: refs.Row}, {Ref: refs.Ref{Sigil: '#', Name: "fin_leads/999"}, What: refs.Row}}
	got := refsFinding(found, []string{"#fin_leads/999"}, 0)
	want := "#fin_leads/42 found, 1 row not there that you can read now (#fin_leads/999; kept as written, and checked again when read)"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
