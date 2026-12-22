package doc

import "github.com/rafritts/veratheon-tyrant/internal/mcp/answer"

// Touched is the Data of a doc commit, describe, remove or restore that
// was carried out: which doc and the version the change made, for the
// human API, which shows it the same on a replay.
type Touched struct {
	Path    string
	Version int
	Removed bool `json:",omitempty"`
}

// touched gives a, the answer of an op the API drives, the doc the change
// saved as its Data. An answer that saved nothing is left as it is.
func (s *session) touched(a answer.Answer, err error) (answer.Answer, error) {
	if err != nil || a.Refused() || s.saved == nil {
		return a, err
	}
	return a.WithData(Touched{Path: s.saved.Path, Version: s.saved.Version, Removed: s.saved.Removed})
}
