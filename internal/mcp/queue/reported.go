package queue

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Before a failing bot is offered issue op=open, the fail looks for an
// open issue that already concerns the item: one opened from it, one its
// reason names, one that references the item or a row its payload
// references, or one whose text names its key. Otherwise two vetters
// were offered issue op=open for leads whose issues were already open.

var issueRef = regexp.MustCompile(`#issues/(\d+)`)

// reported is the open issues that concern it, by number, at most a few.
func reported(ctx context.Context, tx *workspace.Tx, it store.QueueItem) ([]int64, error) {
	var ids []int64
	add := func(id int64) {
		if id != 0 && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	add(it.IssueID)
	for _, m := range issueRef.FindAllStringSubmatch(it.Reason, -1) {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		add(n)
	}
	keys := []struct{ kind, key string }{{"item", strconv.FormatInt(it.ID, 10)}}
	from, err := store.WorkRefsFrom(ctx, tx.Conn, "item", it.ID)
	if err != nil {
		return nil, err
	}
	for _, r := range from {
		if r.ToKind == "row" {
			keys = append(keys, struct{ kind, key string }{r.ToKind, r.ToKey})
		}
	}
	for _, k := range keys {
		to, err := store.WorkRefsTo(ctx, tx.Conn, k.kind, k.key)
		if err != nil {
			return nil, err
		}
		for _, r := range to {
			if r.FromKind == "issue" {
				add(r.FromID)
			}
		}
	}
	open, _, err := store.ListIssues(ctx, tx.Conn, store.IssueFilter{Statuses: []string{store.IssueOpen, store.IssueInProgress, store.IssueBlocked}})
	if err != nil {
		return nil, err
	}
	names := []string{Ref(it.Queue, it.ID)}
	if len(it.Key) >= 3 {
		names = append(names, it.Key)
	}
	active := map[int64]bool{}
	for _, is := range open {
		active[is.ID] = true
		for _, n := range names {
			if strings.Contains(is.Title, n) || strings.Contains(is.Body, n) {
				add(is.ID)
			}
		}
	}
	var out []int64
	for _, id := range ids {
		if active[id] && len(out) < 3 {
			out = append(out, id)
		}
	}
	return out, nil
}

// reportedLine is the fail receipt's word on issues already open. A
// description that says to open an issue is answered too: a bot was left to
// choose between it and the comment.
func reportedLine(ids []int64, description string) string {
	var rs []string
	for _, id := range ids {
		rs = append(rs, fmt.Sprintf("#issues/%d", id))
	}
	l := "already reported: " + strings.Join(rs, ", ") + "; issue op=comment adds to it"
	if strings.Contains(strings.ToLower(description), "issue") {
		return l + ", and is the issue the description asks for here"
	}
	return l + " rather than open another"
}

// hiddenIssuesLine is the same word for a bot with no Grant to read
// issues/: how many, never which.
func hiddenIssuesLine(n int) string {
	if n == 1 {
		return "1 open issue already concerns these items, in issues/, which no Grant lets you read"
	}
	return fmt.Sprintf("%d open issues already concern these items, in issues/, which no Grant lets you read", n)
}

// takeReportedLine is a taken item's word on issues already open about
// it or its row; "" when none is. A bot with no Grant to read issues/ is
// told how many, never which.
func takeReportedLine(tx *workspace.Tx, ids []int64) string {
	if len(ids) == 0 {
		return ""
	}
	if !tx.May(grants.Read, grants.Folder(store.FolderIssue)) {
		if len(ids) == 1 {
			return "already reported: 1 open issue concerns this item, in issues/, which no Grant lets you read"
		}
		return fmt.Sprintf("already reported: %d open issues concern this item, in issues/, which no Grant lets you read", len(ids))
	}
	var rs []string
	for _, id := range ids {
		rs = append(rs, fmt.Sprintf("#issues/%d", id))
	}
	return fmt.Sprintf("already reported: %s concerns this item; issue op=comment id=%d adds to it rather than open another", strings.Join(rs, ", "), ids[0])
}
