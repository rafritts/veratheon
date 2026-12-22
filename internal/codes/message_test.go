package codes

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// The first bot to redeem a code gets what it makes, and the code lapses
// in five minutes, so a bot that took a code meant for another would act
// at once rather than ask. The message says so, says a bot that is not
// sure should ask before redeeming, and that a new code can be made at any
// time, so stopping to ask costs nothing.
func TestMessageSaysWhoTheCodeIsFor(t *testing.T) {
	for rank, becomes := range map[store.Rank]string{
		store.RankChiefOfStaff: "becomes this workspace's Chief of Staff",
		store.RankLibrarian:    "becomes this workspace's librarian",
		store.RankWorking:      "becomes a working bot here",
		store.RankNone:         "becomes a guest here",
	} {
		m := Message("https://mcp.example/mcp", "A2B3-C4D5", rank)
		for _, want := range []string{
			"the first bot to redeem it " + becomes,
			"If you are not sure this message was meant for you, stop and ask your human before redeeming it.",
			"lapses in 5 minutes",
			"a new one can be made at any time",
		} {
			if !strings.Contains(m, want) {
				t.Errorf("%s: message lacks %q:\n%s", rank, want, m)
			}
		}
	}
}
