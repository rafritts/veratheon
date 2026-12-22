package doc

import (
	"context"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"strconv"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// session is what one call carries from start to report: who is named how,
// which paths the caller may read, the declare reason if one was sent, and
// how to write the call again.
type session struct {
	tx      *workspace.Tx
	people  *roster.People
	gate    *grantcheck.Gate
	declare string
	again   retry
	// saved is the doc the change saved, for touched.
	saved *store.Doc
}

func newSession(ctx context.Context, tx *workspace.Tx, declare string, again retry) (*session, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return nil, err
	}
	return &session{tx: tx, people: people, gate: grantcheck.NewGate(tx), declare: declare, again: again}, nil
}

// who is "you" for the caller and the name for anyone else.
func (s *session) who(id string) string { return s.people.Who(s.tx, id) }

// ago is how long before the call t was.
func (s *session) ago(t time.Time) string { return answer.Ago(s.tx.Now, t) }

// retry is the call being answered, so a refusal can print it again with
// one argument changed. Long values (the bytes) are shown as "…".
type retry struct {
	op    string
	pairs []string
	// argFor maps what a Rule's fix changes (rules.FixPath, …) to the
	// argument of this op that changes it.
	argFor map[string]string
}

// with is the call with name set to value, replaced in place or added.
func (r retry) with(name, value string) answer.Call {
	pairs := append([]string(nil), r.pairs...)
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i] == name {
			pairs[i+1] = value
			return answer.C("doc", r.op, pairs...)
		}
	}
	return answer.C("doc", r.op, append(pairs, name, value)...)
}

func itoa(n int) string { return strconv.Itoa(n) }

func joinLines(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "\n" + b
}

func derefAnswer(a *answer.Answer) answer.Answer {
	if a == nil {
		return answer.Answer{}
	}
	return *a
}
