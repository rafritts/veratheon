package library

import (
	"regexp"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// claimsOwner finds an area purpose that says who owns the area. The
// purpose is the author's text and stays; but a bot reading "owned by the
// workshop bot" beside a different custodian is misled unless the answer
// says custody is separate.
var claimsOwner = regexp.MustCompile(`(?i)\b(owned by|owner|owns|belongs to|run by|managed by|maintained by|custodian)\b`)

var purposeWord = regexp.MustCompile(`[a-z0-9][a-z0-9_-]*`)

// ownerClaim is the checked: line for a purpose that names an owner who
// is not the custodian: who answers instead, and the call that makes the
// named bot custodian (to=@… when the purpose names no bot that exists).
func ownerClaim(tx *workspace.Tx, purpose, folder string, people *roster.People, pl locate.Place) (string, bool) {
	if !claimsOwner.MatchString(purpose) {
		return "", false
	}
	to := "@…"
	for _, w := range purposeWord.FindAllString(strings.ToLower(purpose), -1) {
		p, ok := people.ByName(w)
		if !ok || p.Evicted || !p.Kind.Agent() {
			continue
		}
		if who := people.Custodian(tx, p.ID); pl.Custodian == who || strings.HasPrefix(pl.Custodian, who+" (") {
			return "", false
		}
		to = "@" + p.Name
		break
	}
	return "it names an owner, but custody is separate: the custodian of " + folder + " is " + pl.Custodian + " until " +
		answer.C("library", "custody", "on", folder, "to", to).String() + " names one", true
}
