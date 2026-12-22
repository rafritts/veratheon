package look

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A Chief of Staff looked at a bot, saw its groups but not
// its Grants, and made a Grant the bot already held. Those who make Grants,
// the human and the bot itself see each Grant and how it is held; another
// bot does not.
func TestLookAtABotShowsItsGrantsToThoseWhoMayKnow(t *testing.T) {
	s := newScene(t)
	const line = "Grants (3, besides manage in its home folder): write on area general, through group everyone; write on area issues, through group everyone; read on finance/, through group readers"
	cases := []struct {
		name  string
		cred  workspace.Credential
		shown bool
	}{
		{"chief of staff", s.Redeem("helper", store.KindBot, store.RankChiefOfStaff), true},
		{"librarian", s.Redeem("keeper", store.KindBot, store.RankLibrarian), true},
		{"human", s.Redeem("owner", store.KindHuman, store.RankHuman), true},
		{"itself", s.sales, true},
		{"another bot", s.finance, false},
		{"a guest", s.guest, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text := s.look(c.cred, "show", verb.Args{"at": "@sales-bot"}).Render()
			if c.shown {
				has(t, text, line)
			} else {
				hasNot(t, text, "Grants")
			}
		})
	}
	own := s.look(s.finance, "show", verb.Args{"at": "@finance-bot"}).Render()
	has(t, own, "write on area finance, by name")
}
