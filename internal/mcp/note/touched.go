package note

import (
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
)

// Touched is the Data of a note write, move, remove or restore that was
// carried out: which note, where it now is and the version the change
// made, for the human API, which reads the note by it on a replay too.
type Touched struct {
	ID      int64
	Path    string
	Version int
	Removed bool `json:",omitempty"`
}

// touched gives a, the answer of an op the API drives, the note the
// change saved as its Data. An answer that saved nothing is left as it is.
func (s *session) touched(a answer.Answer, err error) (answer.Answer, error) {
	if err != nil || a.Refused() || s.saved == nil {
		return a, err
	}
	n := s.saved
	return a.WithData(Touched{ID: n.ID, Path: n.Path, Version: n.Version, Removed: n.Removed})
}
