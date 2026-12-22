package issue

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// session is what an op on one issue carries: the issue, already checked
// readable, and who is named how.
type session struct {
	tx     *workspace.Tx
	people *roster.People
	issue  store.Issue
}

// load finds an issue for an op that needs level on issues/. A refusal
// comes back for a number that is no issue, or a missing Grant.
func load(ctx context.Context, tx *workspace.Tx, id int64, level grants.Level) (*session, *answer.Refusal, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	if ref, err := grantcheck.Allow(ctx, tx, people, level, folder); err != nil || ref != nil {
		return nil, ref, err
	}
	i, err := store.IssueByID(ctx, tx.Conn, id)
	if obs.CodeOf(err) == obs.NotFound {
		last, err := store.LastIssueID(ctx, tx.Conn)
		if err != nil {
			return nil, nil, err
		}
		fix := answer.C("issue", "list", "status", "all")
		why := fmt.Sprintf("There is no issue %s; the last opened is %s.", Ref(id), Ref(last))
		if last == 0 {
			why = fmt.Sprintf("There is no issue %s; none has been opened yet.", Ref(id))
		}
		return nil, &answer.Refusal{Code: obs.NotFound, Why: why, Fix: &fix}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return &session{tx: tx, people: people, issue: i}, nil, nil
}

// mayClose checks the caller's standing to close or reopen the issue, and
// records what gave it for the trail. In order: the opener; the assignee
// or a member of the assigned group; a holder of manage on issues/ through
// a Grant or custody; the librarian and the human, by rank, which is not
// an override; the Chief of Staff, by rank, recorded as an override.
// Standing cannot be switched off; a Convention can ask a bot not to use
// it.
func (s *session) mayClose(ctx context.Context) (string, *answer.Refusal, error) {
	tx, i := s.tx, s.issue
	switch {
	case tx.Caller.ID != "" && i.OpenedBy == tx.Caller.ID:
		tx.Via("opener")
		return "you opened it", nil, nil
	case holds(tx.Caller, i):
		tx.Via("assignee")
		return "it is assigned to you or your group", nil, nil
	}
	d, err := tx.Decide(grants.Manage, folder)
	if err != nil {
		return "", nil, err
	}
	switch {
	case d.Allowed && !d.Override:
		return "manage on issues/, through " + d.Via, nil, tx.Allow(grants.Manage, folder)
	case tx.Caller.Rank == store.RankLibrarian:
		tx.Via("librarian")
		return "the librarian closes and reopens any issue", nil, nil
	case tx.Caller.Rank == store.RankChiefOfStaff:
		return "the Chief of Staff closes and reopens any issue, as an override", nil, tx.Allow(grants.Manage, folder)
	case tx.Caller.Rank == store.RankHuman:
		return "the human closes and reopens any issue", nil, tx.Allow(grants.Manage, folder)
	}
	fix := answer.AskForGrant(d.Missing)
	return "", &answer.Refusal{Code: obs.NoManageGrant,
		Why:     fmt.Sprintf("Only %s's opener, its assignee (or a member of the assigned group), a holder of manage on issues/, the librarian, the Chief of Staff or the human closes or reopens it.", Ref(i.ID)),
		Missing: d.Missing + ", or being the issue's opener or assignee",
		Have:    grantcheck.Have(d), Fix: &fix, Custodian: s.custodian(ctx)}, nil
}

// custodian is who answers for issues/.
func (s *session) custodian(ctx context.Context) string {
	pl, err := locate.Path(ctx, s.tx, s.people, store.FolderIssue)
	if err != nil {
		return ""
	}
	return pl.Custodian
}

// where is the where: line of every answer about issues.
func where(ctx context.Context, tx *workspace.Tx, people *roster.People) (string, error) {
	pl, err := locate.Path(ctx, tx, people, store.FolderIssue)
	if err != nil {
		return "", err
	}
	return pl.String(), nil
}

// CanClose says, recording nothing, whether the caller could close the
// issue: for next: lines.
func CanClose(tx *workspace.Tx, i store.Issue) bool {
	if i.OpenedBy == tx.Caller.ID || holds(tx.Caller, i) {
		return true
	}
	switch tx.Caller.Rank {
	case store.RankLibrarian, store.RankChiefOfStaff, store.RankHuman:
		return true
	}
	return tx.May(grants.Manage, folder)
}
