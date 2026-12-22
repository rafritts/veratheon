package enter

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// takeHint follows the queue plate when it suggests a take: the n= of the
// suggestion is left to fill in, and the lease named is that of the queue
// the suggestion takes from. A bot read n=3 as neither, took seven on a
// five-minute lease and found it tight; another with seven waiting read a
// suggested n=3 as advice, so none is given.
func takeHint(ctx context.Context, conn *sql.Conn, calls []answer.Call) (string, error) {
	for _, c := range calls {
		if c.Verb != "queue" || c.Op != "take" {
			continue
		}
		for _, a := range c.Args {
			if a.Name != "queue" {
				continue
			}
			q, err := store.QueueByName(ctx, conn, a.Value)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("  n= is yours: what you can finish in a %s lease", leaseWords(q.LeaseMinutes)), nil
		}
	}
	return "", nil
}

// leaseWords is a lease as lease= takes it: "5m", "1h", "90m".
func leaseWords(minutes int) string {
	if minutes >= 60 && minutes%60 == 0 {
		return fmt.Sprintf("%dh", minutes/60)
	}
	return fmt.Sprintf("%dm", minutes)
}
