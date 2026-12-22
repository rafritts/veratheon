package note

import (
	"context"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// session is what one changing call carries from start to report: who is
// named how, which notes the caller may read, the declare reason if one
// was sent, and how to write the call again.
type session struct {
	tx      *workspace.Tx
	people  *roster.People
	gate    *grantcheck.Gate
	declare string
	again   retry
	// exists says the change is to a note already stored, so a call that
	// names it by path works before this change is made.
	exists bool
	refs   *refs.Resolver
	// sent is the body a write carried, for the receipt to say what was
	// kept of its edges.
	sent string
	// saved is the note the change saved, for touched.
	saved *store.Note
}

// resolver resolves references for the whole call, loading what it needs
// once.
func (s *session) resolver() *refs.Resolver {
	if s.refs == nil {
		s.refs = &refs.Resolver{Conn: s.tx.Conn, Readable: s.gate.Readable, Sees: grantcheck.Sees(s.tx)}
	}
	return s.refs
}

func newSession(ctx context.Context, tx *workspace.Tx, declare string, again retry) (*session, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return nil, err
	}
	return &session{tx: tx, people: people, gate: grantcheck.NewGate(tx), declare: declare, again: again}, nil
}

// retry is the call being answered, so a refusal can print it again with
// one argument changed. Long values (a body, a list of edits) are shown as
// "…": the bot has them.
type retry struct {
	op    string
	pairs []string
	// argFor maps what a Rule's fix changes (rules.FixPath, FixBody, …) to
	// the argument of this op that changes it. A fix with no entry cannot
	// be made by this op.
	argFor map[string]string
}

// with is the call with name set to value, replaced in place or added.
func (r retry) with(name, value string) answer.Call {
	pairs := append([]string(nil), r.pairs...)
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i] == name {
			pairs[i+1] = value
			return answer.C("note", r.op, pairs...)
		}
	}
	return answer.C("note", r.op, append(pairs, name, value)...)
}

// declareArg is the argument every changing op takes to break a Rule on
// purpose.
var declareArg = verb.Arg{Name: "declare", Type: verb.String,
	Summary: "Break a Rule here on purpose: your reason, recorded for the librarian. Only needed when a write was refused by a Rule. At most 500 bytes."}

// declareFrom reads the declare argument.
func declareFrom(args verb.Args) (string, error) {
	s, err := args.String("declare")
	if err != nil {
		return "", err
	}
	s = strings.TrimSpace(s)
	if args.Has("declare") && s == "" {
		return "", obs.E(obs.BadRequest, "argument declare must say why the Rule is broken on purpose", nil)
	}
	if len(s) > rules.MaxReason {
		return "", obs.Ef(obs.BadRequest, nil, "argument declare is over %d bytes", rules.MaxReason)
	}
	return s, nil
}
