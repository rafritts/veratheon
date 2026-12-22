package look

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/issue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// The issues area holds issues and the queues area holds queues, not
// notes: look shows what each holds and hands over to the issue or queue
// verb, rather than listing an empty folder.

var issuesFolder = grants.Folder(store.FolderIssue)

// issue is look at #issues/14: its line, at summary size, and the call that
// reads it.
func (v *viewer) issue(ctx context.Context, i store.Issue) (answer.Answer, error) {
	if refusal, err := grantcheck.Allow(ctx, v.tx, v.people, grants.Read, issuesFolder); err != nil || refusal != nil {
		return answer.Answer{Refusal: refusal}, err
	}
	body := "look: " + issue.Line(v.tx, v.people, i)
	return answer.Answer{Body: body, Next: []answer.Call{answer.C("issue", "read", "id", issue.ID(i.ID))}}, nil
}

// workFolder is look at issues/ or queues/.
func (v *viewer) workFolder(ctx context.Context, folder string) (answer.Answer, error) {
	if folder == store.FolderQueue {
		a, err := queue.List(ctx, v.tx)
		a.Body = "look: queues/\n" + a.Body
		return a, err
	}
	if refusal, err := grantcheck.Allow(ctx, v.tx, v.people, grants.Read, issuesFolder); err != nil || refusal != nil {
		return answer.Answer{Refusal: refusal}, err
	}
	words, err := v.issueWords(ctx)
	if err != nil {
		return answer.Answer{}, err
	}
	pl, err := locate.Path(ctx, v.tx, v.people, folder)
	if err != nil {
		return answer.Answer{}, err
	}
	body := fmt.Sprintf("look: issues/\n  the team's issues: %s\n  where: %s", words, pl)
	return answer.Answer{Body: body, Next: []answer.Call{answer.C("issue", "list", "for", "me"), answer.C("issue", "list")}}, nil
}

// workWords is what the workspace listing says a work area holds, in
// place of a count of notes.
func (v *viewer) workWords(ctx context.Context, a store.Area) (string, error) {
	if a.Folder == store.FolderQueue {
		return queue.Words(ctx, v.tx, false)
	}
	if !v.tx.May(grants.Read, issuesFolder) {
		return "issues, which you do not have the Grant to read", nil
	}
	return v.issueWords(ctx)
}

func (v *viewer) issueWords(ctx context.Context) (string, error) {
	counts, err := store.IssueCounts(ctx, v.tx.Conn, store.IssueFilter{})
	if err != nil {
		return "", err
	}
	active := counts[store.IssueOpen] + counts[store.IssueInProgress] + counts[store.IssueBlocked]
	closed := counts[store.IssueDone] + counts[store.IssueDropped]
	parts := []string{answer.Count(active, "active issue")}
	if closed > 0 {
		parts = append(parts, fmt.Sprintf("%d closed", closed))
	}
	return strings.Join(parts, ", ") + " · issue op=list", nil
}

// isWorkFolder reports a folder that holds issues or queues, not notes.
func isWorkFolder(folder string) bool {
	return folder == store.FolderIssue || folder == store.FolderQueue
}
