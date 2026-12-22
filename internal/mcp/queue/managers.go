package queue

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
)

// managers names who may requeue and drop in the queue, for an undo line
// told to a bot that may not: "@atlas (custodian), the librarian and the
// Chief of Staff", rather than offering a vetter requeue and drop as its
// undo, neither of which it could make.
func (s *session) managers(ctx context.Context) string {
	var who []string
	if g, err := LoadGrants(ctx, s.tx); err == nil {
		if as, err := g.Of(ctx, s.tx, s.q); err == nil {
			for _, a := range as {
				switch {
				case a.Custody():
					who = append(who, "@"+s.people.Name(a.PrincipalID)+" (custodian)")
				case a.Level == grants.Manage && a.Group != "":
					who = append(who, "@"+a.Group)
				case a.Level == grants.Manage:
					who = append(who, "@"+s.people.Name(a.PrincipalID))
				}
			}
		}
	}
	who = append(who, "the librarian and the Chief of Staff")
	if len(who) == 1 {
		return who[0]
	}
	return strings.Join(who[:len(who)-1], ", ") + ", " + who[len(who)-1]
}
