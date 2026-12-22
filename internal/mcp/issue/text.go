package issue

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// readText reads what the caller writes on an issue, as a comment's body
// is read: references, @ mentions, and the checked: line's words on them.
// Naming yourself puts nothing on your plate, as on a comment thread.
func readText(ctx context.Context, tx *workspace.Tx, text string) (comment.Text, error) {
	t, err := comment.ReadText(ctx, tx, grantcheck.NewGate(tx), text, limits.CommentRefs)
	t.Mentions = unnamed(t.Mentions, tx.Caller.ID)
	return t, err
}

// mentionsOf is the mentions of an issue's title and text together. The
// issue is its opener's, so naming the opener in it ("Filed by @me") puts
// nothing more on their plate, whoever writes the text.
func mentionsOf(ctx context.Context, tx *workspace.Tx, opener, title, body string) (comment.Text, error) {
	t, err := comment.ReadText(ctx, tx, grantcheck.NewGate(tx), title+"\n"+body, limits.CommentRefs)
	t.Mentions = unnamed(t.Mentions, opener)
	return t, err
}

// unnamed drops a principal from stored mentions (" p:<id> g:<name> "),
// keeping the form; "" when nobody is left.
func unnamed(mentions, id string) string {
	m := strings.Replace(mentions, " p:"+id+" ", " ", 1)
	if strings.TrimSpace(m) == "" {
		return ""
	}
	return m
}

// keepRefs records what the text referenced, for the issue's references
// and for the backlinks of what it names. A reference that names nothing
// is not kept.
func keepRefs(ctx context.Context, tx *workspace.Tx, id int64, found []refs.Target) error {
	var rs []store.WorkRef
	for _, t := range found {
		kind, key := refKey(t)
		if kind == "" {
			continue
		}
		rs = append(rs, store.WorkRef{FromKind: "issue", FromID: id, Written: t.Ref.String(), Text: t.Ref.Written(), ToKind: kind, ToKey: key, At: tx.Now})
	}
	return store.AddWorkRefs(ctx, tx.Conn, rs)
}

// refKey is what a resolved reference names, by key; "" for nothing.
func refKey(t refs.Target) (kind, key string) {
	switch t.What {
	case refs.Principal:
		return "principal", t.Principal.ID
	case refs.Group:
		return "group", t.Group.Name
	case refs.Note:
		return "note", strconv.FormatInt(t.Note.ID, 10)
	case refs.Doc:
		return "doc", strconv.FormatInt(t.Doc.ID, 10)
	case refs.Table:
		return "table", t.Table
	case refs.Row:
		return "row", t.Table + "/" + t.RowID
	case refs.Issue:
		return "issue", strconv.FormatInt(t.Issue.ID, 10)
	case refs.Queue:
		return "queue", t.Queue.Name
	case refs.Item:
		return "item", strconv.FormatInt(t.Item.ID, 10)
	}
	return "", ""
}

// firstLine is a text's first line, for one-line summaries.
func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// quote is text clipped for a one-line summary, quoted.
func quote(s string, n int) string { return strconv.Quote(answer.Clip(firstLine(s), n)) }

// titleSlack is how much longer than its cut a title naming what it lost
// may make a line.
const titleSlack = 10

// quoteTitle is an issue title clipped to about n runes and quoted.
// Titles that differ only in the record they name ("Malformed
// phone: Lantern Security Patrols (#22 in…") lost that record to the cut,
// and a bot spent a read to tell them apart. A cut title names the
// references it lost after the quote, "(also #22 in sales_metro)", and is
// cut shorter to make room, so the line grows by at most titleSlack runes;
// a title that would lose a reference but fits in that slack is whole.
func quoteTitle(title string, n int) string {
	t := strings.Join(strings.Fields(title), " ")
	kept, lost := clipTitle(t, n)
	if len(lost) == 0 {
		return strconv.Quote(kept)
	}
	if utf8.RuneCountInString(t) <= n+titleSlack {
		return strconv.Quote(t)
	}
	also := " (also " + strings.Join(lost, ", ") + ")"
	// A shorter cut loses at least what the first one did.
	kept, lost = clipTitle(t, max(n+titleSlack-utf8.RuneCountInString(also), n/2))
	return strconv.Quote(kept) + " (also " + strings.Join(lost, ", ") + ")"
}

// clipTitle is t clipped to n runes and the references, up to four, not
// wholly kept. A reference the cut splits is dropped from the kept text
// too, rather than left half written.
func clipTitle(t string, n int) (string, []string) {
	c := answer.Clip(t, n)
	if c == t {
		return t, nil
	}
	shown := len(strings.TrimSuffix(c, "…"))
	var lost []string
	for _, r := range refs.Parse(t) {
		w := r.String()
		if r.In > 0 {
			w = r.Text
		}
		if r.Between || r.Start+len(w) <= shown || slices.Contains(lost, w) {
			continue
		}
		if len(lost) == 0 && r.Start < shown {
			shown = r.Start
		}
		if len(lost) == 4 {
			break
		}
		lost = append(lost, w)
	}
	if len(lost) == 0 {
		return c, nil
	}
	return strings.TrimRight(t[:shown], " ,;:([") + "…", lost
}

// bareInTitle tells a writer that "#2" in its title linked nothing, with
// the forms that would; "" when the title has none. A Chief of Staff could
// not tell whether its title linked the row.
func bareInTitle(title string) string {
	bare := refs.BareNumbers(title)
	if len(bare) == 0 {
		return ""
	}
	shown := bare
	if len(shown) > 3 {
		shown = shown[:3]
	}
	n := strings.TrimPrefix(bare[0], "#")
	verb := "links"
	if len(bare) > 1 {
		verb = "link"
	}
	return strings.Join(shown, ", ") + " " + verb + ` nothing; a row is #<table>/` + n + ` or "#` + n + ` in <table>", an issue #issues/` + n
}
