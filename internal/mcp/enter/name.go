package enter

import (
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

const maxNameLen = limits.BotNameBytes

// folderName turns the name an agent gave into the name of its home folder:
// lower case letters, digits and single hyphens. "Veratheon Coding Agent"
// becomes "veratheon-coding-agent".
func folderName(given string) (string, error) {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(given) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	name := strings.Trim(b.String(), "-")
	if len(name) > maxNameLen {
		name = strings.TrimRight(name[:maxNameLen], "-")
	}
	if name == "" {
		return "", obs.E(obs.BadRequest, "argument name must contain letters or digits", nil)
	}
	// Veratheon's own principals are named veratheon-…; a bot or guest
	// given the next free name (veratheon-support-2) would read as one of
	// them in every listing and history, so the name is refused instead.
	if strings.HasPrefix(name, "veratheon") {
		return "", obs.E(obs.BadRequest, "argument name cannot begin with veratheon: those names are kept for Veratheon itself. Choose another, such as report-writer; the code was not used", nil)
	}
	return name, nil
}
