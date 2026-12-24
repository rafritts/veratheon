package issue

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon/internal/store"
)

// maxShownRefs is the most references, and the most referrers, a read
// lists.
const maxShownRefs = 8

// references is what the issue has referenced, each named as it is now (a
// note moved since is shown at its current path), and what refers to the
// issue: notes whose current version does, and other issues.
func (s *session) references(ctx context.Context) (string, error) {
	tx := s.tx
	out, err := store.WorkRefsFrom(ctx, tx.Conn, "issue", s.issue.ID)
	if err != nil {
		return "", err
	}
	var lines []string
	for _, r := range out {
		if r.ToKind == "principal" || r.ToKind == "group" {
			continue
		}
		lines = append(lines, "  "+s.nowNamed(ctx, r))
	}
	var b strings.Builder
	if len(lines) > 0 {
		b.WriteString("references:")
		writeCapped(&b, lines)
	}
	in, err := store.WorkRefsTo(ctx, tx.Conn, "issue", strconv.FormatInt(s.issue.ID, 10))
	if err != nil {
		return "", err
	}
	notes, err := store.IssueReferrers(ctx, tx.Conn, s.issue.ID)
	if err != nil {
		return "", err
	}
	var by []string
	seen := map[int64]bool{}
	for _, r := range in {
		if r.FromKind == "issue" && r.FromID != s.issue.ID && !seen[r.FromID] {
			seen[r.FromID] = true
			by = append(by, "  "+Ref(r.FromID)+" (issue)")
		}
	}
	for _, n := range notes {
		by = append(by, "  #"+n.Path+" (note)")
	}
	if len(by) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("referred to by:")
		writeCapped(&b, by)
	}
	return b.String(), nil
}

func writeCapped(b *strings.Builder, lines []string) {
	for k, l := range lines {
		if k == maxShownRefs {
			fmt.Fprintf(b, "\n  … and %d more", len(lines)-k)
			return
		}
		b.WriteString("\n" + l)
	}
}

// nowNamed is a kept reference as the thing it named is called now.
func (s *session) nowNamed(ctx context.Context, r store.WorkRef) string {
	tx := s.tx
	id, _ := strconv.ParseInt(r.ToKey, 10, 64)
	switch r.ToKind {
	case "note":
		if n, err := store.NoteInfoByID(ctx, tx.Conn, id); err == nil {
			if w, _, _ := strings.Cut(r.Written, " "); w != "#"+n.Path {
				return fmt.Sprintf("%s  now note #%s · call: note op=read path=%s", r.Written, n.Path, n.Path)
			}
			return fmt.Sprintf("%s  note · call: note op=read path=%s", r.Written, n.Path)
		}
	case "doc":
		if d, err := store.DocInfoByID(ctx, tx.Conn, id); err == nil {
			return fmt.Sprintf("%s  doc #%s · call: doc op=read path=%s", r.Written, d.Path, d.Path)
		}
	case "issue":
		if i, err := store.IssueByID(ctx, tx.Conn, id); err == nil {
			return fmt.Sprintf("%s  issue, %s: %s · call: issue op=read id=%d", r.Written, Words(i.Status), quote(i.Title, 60), i.ID)
		}
	case "table", "row":
		return r.Written + "  " + r.ToKind + " · call: look at=" + r.Written
	case "queue":
		if q, err := store.QueueByName(ctx, tx.Conn, r.ToKey); err == nil && q.RemovedAt.IsZero() {
			return fmt.Sprintf("%s  queue · call: queue op=read queue=%s", r.Written, q.Name)
		}
	case "item":
		if it, err := store.QueueItemByID(ctx, tx.Conn, id); err == nil {
			title := ""
			if it.Title != "" {
				title = ": " + quote(it.Title, 60)
			}
			return fmt.Sprintf("%s  item of queue %s, %s%s · call: queue op=read id=%d", r.Written, it.Queue, it.State, title, it.ID)
		}
	}
	return r.Written + "  names nothing now"
}
