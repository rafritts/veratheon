package find

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Guests are indexed as bots but listed apart (kind=guest), so a bot
// looking for bots, or for a guest by that word, would read their absence
// as there being none. Such a search says how many guests the caller may
// see and the call that lists them.

// guestWords are the query words that ask for guests.
var guestWords = map[string]bool{"guest": true, "guests": true}

// guestsPointed says whether the search should point to the guests: it
// asks for bots and not guests, or its words name guests.
func (r request) guestsPointed() bool {
	if r.kinds[kindGuest] {
		return false
	}
	return r.kinds[kindBot] || r.namesGuests()
}

// namesGuests says whether a word of the query is guest or guests.
func (r request) namesGuests() bool {
	for _, t := range r.query.Terms {
		for _, w := range t.Words {
			if guestWords[w] {
				return true
			}
		}
	}
	return false
}

// countGuests is how many guests the caller may see, by the same reading
// rules a kind=guest listing applies.
func (s *searcher) countGuests(ctx context.Context) (int, error) {
	bots, err := store.AllSearchEntries(ctx, s.tx.Conn, kindBot)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range bots {
		p, ok := s.people.ByName(e.Name)
		if !ok || p.Kind != store.KindGuest {
			continue
		}
		ok, _, err := s.access(ctx, e, "")
		if err != nil {
			return 0, err
		}
		if ok {
			n++
		}
	}
	return n, nil
}

// guestsLine says where the guests are, and offers the call: first when
// the words asked for guests or nothing was found, else after the rest.
func (res *result) guestsLine(a *answer.Answer) string {
	if res.guests == 0 {
		return ""
	}
	call := answer.C("find", "", "kind", kindGuest)
	if res.s.r.namesGuests() || len(res.hits) == 0 {
		a.Next = append([]answer.Call{call}, a.Next...)
	} else {
		a.Next = append(a.Next, call)
	}
	return fmt.Sprintf("guests: %s, listed apart from bots: find kind=guest", plural(res.guests, "guest you may see", "guests you may see"))
}
