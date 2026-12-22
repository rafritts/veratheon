package note

import (
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/lineage"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// The checks on what a note is made of, the same for note op=write and for
// each line of note op=load, so a load can never store what a write would
// refuse. arg names the argument (or the line's field) in the refusal.

func checkTitle(arg, title string) error {
	if strings.ContainsRune(title, '\n') || len(title) > limits.NoteTitleBytes {
		return obs.Ef(obs.BadRequest, nil, "argument %s must be one line of at most %d bytes", arg, limits.NoteTitleBytes)
	}
	return nil
}

func checkBody(arg, body string) error {
	if len(body) > maxBody {
		return obs.Ef(obs.TooLarge, nil, "argument %s is over %d bytes", arg, maxBody)
	}
	return refuseWrapper(arg, body)
}

// cleanSources drops blank sources and refuses more than one change may
// declare.
func cleanSources(arg string, list []string) ([]string, error) {
	var out []string
	for _, s := range list {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	if len(out) > lineage.MaxSources {
		return nil, obs.Ef(obs.BadRequest, nil, "argument %s may hold at most %d sources", arg, lineage.MaxSources)
	}
	return out, nil
}
