package library

import (
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// cleanName checks a name for a group or an area: lower case letters,
// digits and hyphens, so that it can follow @ or stand in a path.
func cleanName(arg, s string) (string, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "@")
	bad := obs.Ef(obs.BadRequest, nil, "argument %s must be 1 to 40 lower case letters, digits and hyphens, such as finance-reports", arg)
	if s == "" || len(s) > 40 || s[0] == '-' {
		return "", bad
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return "", bad
		}
	}
	return s, nil
}

// oneLine checks a purpose: one plain line.
func oneLine(arg, s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.ContainsRune(s, '\n') || len(s) > 300 {
		return "", obs.Ef(obs.BadRequest, nil, "argument %s must be one line of at most 300 bytes", arg)
	}
	return s, nil
}
