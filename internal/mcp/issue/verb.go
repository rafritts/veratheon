// Package issue is the issue verb: tracked tickets. Each has a number that
// is never reused (#issues/14), a status, at most one assignee (@tyrant,
// @human, or nobody), labels, and a timeline that holds every change and
// the whole discussion. Nobody is woken: an issue surfaces through the
// briefing's plate and issue op=list for=me.
//
// The human API works through the same functions, so the website and
// Tyrant always see the same issue.
package issue

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/locate"
	"github.com/rafritts/veratheon/internal/mcp/roster"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// Verb is the issue tool.
var Verb = verb.Verb{
	Name:    "issue",
	Summary: "Issues: tickets opened, assigned, and closed; op=list for=me is your plate.",
	Ops:     []verb.Op{listOp, readOp, openOp, changeOp, commentOp, closeOp},
	Forms:   "id= takes 14, #14, issues/14 or #issues/14. assign= takes @tyrant, @human, me or none. Anywhere you write, #issues/14 references an issue.",
}

// session is what an op on one issue carries: the issue and who is named how.
type session struct {
	tx     *workspace.Tx
	people *roster.People
	issue  store.Issue
}

// load finds an issue by number. A refusal comes back for a number that is
// no issue.
func load(ctx context.Context, tx *workspace.Tx, id int64) (*session, *answer.Refusal, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return nil, nil, err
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

// where is the where: line of every answer about issues.
func where(ctx context.Context, tx *workspace.Tx) (string, error) {
	pl, err := locate.Path(ctx, tx, store.FolderIssue)
	if err != nil {
		return "", err
	}
	return pl.String(), nil
}

// Ref is how an issue is named in text and answers: #issues/14.
func Ref(id int64) string { return "#" + Path(id) }

// Path is the issue's path, as Rules and the trail see it: issues/14.
func Path(id int64) string { return store.FolderIssue + strconv.FormatInt(id, 10) }

// ID is the number as a call argument: 14.
func ID(id int64) string { return strconv.FormatInt(id, 10) }

// ParseID reads 14, #14, issues/14 or #issues/14.
func ParseID(s string) (int64, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	s = strings.TrimPrefix(s, store.FolderIssue)
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, obs.E(obs.BadRequest, "argument id must be an issue number such as 14 or #issues/14", nil)
	}
	return n, nil
}

func idArg(args verb.Args) (int64, error) { return issueArg(args, "id") }

// issueArg reads an argument naming an issue, sent as a number or text.
func issueArg(args verb.Args, name string) (int64, error) {
	if v, ok := args[name].(float64); ok {
		return ParseID(strconv.FormatInt(int64(v), 10))
	}
	s, err := args.Need(name)
	if err != nil {
		return 0, err
	}
	n, err := ParseID(s)
	if err != nil && name != "id" {
		return 0, obs.Ef(obs.BadRequest, nil, "argument %s must be an issue number such as 14 or #issues/14", name)
	}
	return n, err
}

// Words is how a status reads: "in progress".
func Words(status string) string { return strings.ReplaceAll(status, "_", " ") }
