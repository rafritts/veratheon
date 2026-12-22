package comment

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// session is what a changing op on an existing thread carries: the thread,
// already checked readable, and who is named how.
type session struct {
	tx     *workspace.Tx
	people *roster.People
	th     thread
}

// open loads the thread a comment id names for a change. A refusal comes
// back for an id that is nothing or a thread the caller may not read.
func open(ctx context.Context, tx *workspace.Tx, id int64) (*session, *answer.Refusal, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	th, ref, err := loadThread(ctx, tx, people, id)
	if err != nil || ref != nil {
		return nil, ref, err
	}
	return &session{tx: tx, people: people, th: th}, nil, nil
}

// post adds a comment to the thread as the caller and returns its id and
// what the checked: line says about its references.
func (s *session) post(ctx context.Context, text, event string) (int64, string, error) {
	tx := s.tx
	b, err := readBody(ctx, tx, grantcheck.NewGate(tx), text)
	if err != nil {
		return 0, "", err
	}
	id, err := store.AddComment(ctx, tx.Conn, store.Comment{Thread: s.th.row.ID, Kind: KindOf(tx.Caller), Author: tx.Caller.ID,
		Body: text, Refs: b.refs, Mentions: b.mentions, Event: event, CreatedAt: tx.Now})
	if err != nil {
		return 0, "", err
	}
	return id, b.finding, store.TouchThread(ctx, tx.Conn, s.th.row.ID, tx.Now)
}

// status is the block every change to a thread ends with.
func (s *session) status(ctx context.Context, did, changed string, checks answer.Checks) (*answer.Status, error) {
	where, err := whereOf(ctx, s.tx, s.people, s.th.anchor)
	if err != nil {
		return nil, err
	}
	return &answer.Status{Did: did, Where: where, Changed: changed, Checked: checks}, nil
}

// finish marks a dry run, as every change does.
func finish(tx *workspace.Tx, a answer.Answer) answer.Answer {
	if tx.DryRun {
		a.Status.Did += "  · dry run: not applied"
		a.Body = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."
	}
	return a
}

func (s *session) ref() string { return Ref(s.th.row.ID) }
