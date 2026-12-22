// Package issue is the issue verb: the team's tickets. Any bot on the team
// opens, assigns and closes them; each has a number that is never reused
// (#issues/14), a status, at most one assignee (a bot, the human or a
// group), labels, and a timeline that holds every change and the whole
// discussion. Nobody is woken: an issue reaches a bot through its
// briefing's plate and issue op=list for=me. See VERATHEON_APP.md section
// 5, "Issues".
//
// The human API works through the same functions, so the website and a
// bot always see the same issue.
package issue

import (
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Verb is the issue tool.
var Verb = verb.Verb{
	Name:    "issue",
	Summary: "Issues: tickets anyone on the team opens, assigns and closes; op=list for=me is your plate.",
	Ops:     []verb.Op{listOp, readOp, openOp, changeOp, commentOp, closeOp},
	Forms:   "id= takes 14, #14, issues/14 or #issues/14. assign= takes @bot, @group, human or none. Anywhere you write, #issues/14 references an issue.",
}

// folder is what every Grant decision on issues is made on: a Grant on
// area issues or on the folder issues/ covers it.
var folder = grants.Folder(store.FolderIssue)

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
