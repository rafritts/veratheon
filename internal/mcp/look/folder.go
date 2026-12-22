package look

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// entry is one line a folder view lists. name is always something the
// caller can pass back as at=: a folder, a note or doc path, #table.
type entry struct {
	name   string
	facts  string
	latest time.Time
	things int // notes and docs the line stands for: 1, or a subfolder's or name group's count; 0 for a table
}

// groupAt is how many notes or docs must share a name pattern to be shown
// as one line instead of one line each.
const groupAt = 3

var (
	datePart  = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
	digitPart = regexp.MustCompile(`\d+`)
)

// pattern is a note name with its dates and numbers abstracted:
// "log-2026-11-25" is "log-<date>", "report-7" is "report-<n>".
func pattern(name string) string {
	return digitPart.ReplaceAllString(datePart.ReplaceAllString(name, "<date>"), "<n>")
}

func (v *viewer) folder(ctx context.Context, folder string, from int) (answer.Answer, error) {
	tx := v.tx
	if isWorkFolder(folder) {
		return v.workFolder(ctx, folder)
	}
	area, isArea, err := areaOf(ctx, tx.Conn, folder)
	if err != nil {
		return answer.Answer{}, err
	}
	var ap *store.Area
	if isArea {
		ap = &area
	}
	c, err := v.contents(ctx, folder, ap)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(c.things) == 0 && c.hidden == 0 && !isArea && folder != tx.Caller.HomeFolder() && folder != "" {
		return v.nothingAt(ctx, strings.TrimSuffix(folder, "/"))
	}
	pl, err := locate.Path(ctx, tx, v.people, folder)
	if err != nil {
		return answer.Answer{}, err
	}

	entries := v.entries(folder, c.things)
	for _, t := range c.tables {
		entries = append(entries, entry{name: "#" + t.name, facts: v.tableFacts(t), latest: t.changed, things: 1})
	}
	sortEntries(entries)
	var b strings.Builder
	fmt.Fprintf(&b, "look: %s", folder)
	if isArea {
		fmt.Fprintf(&b, "\n  area %s: %s", area.Name, answer.Clip(area.Purpose, 100))
		fmt.Fprintf(&b, "\n  custodian %s · %s you can read", pl.Custodian, c.words())
		if area.TablePrefix != "" {
			fmt.Fprintf(&b, "\n  tables here are named %s…: a table belongs to the area whose prefix starts its name (CREATE TABLE %sleads)", area.TablePrefix, area.TablePrefix)
		}
	} else {
		fmt.Fprintf(&b, "\n  %s · %s you can read", pl, c.words())
	}
	if last := latestThing(c.things); last != nil {
		fmt.Fprintf(&b, " · last change %s by %s", answer.Ago(tx.Now, last.updated), v.people.Who(tx, last.author))
	}
	closed, ask, isClosed := grantcheck.Closed(ctx, tx, folder, len(entries), c.hidden, c.hiddenWords())
	if len(entries) == 0 && !isClosed {
		b.WriteString("\n  nothing filed here yet")
	}
	page := entries[min(from, len(entries)):min(len(entries), from+FolderItems)]
	width := 0
	for _, e := range page {
		width = max(width, len([]rune(e.name)))
	}
	for _, e := range page {
		fmt.Fprintf(&b, "\n  %s%s", answer.Pad(e.name, min(width, 40)+1), e.facts)
	}
	if len(entries) > 0 {
		b.WriteString("\n  " + coveredLine(page, entries))
		if rest := len(entries) - from - len(page); rest > 0 {
			fmt.Fprintf(&b, " · %d more: look at=%s from=%d", rest, folder, from+len(page))
		}
	}
	switch {
	case ask != nil:
		fmt.Fprintf(&b, "\n  %s", closed)
	case c.hidden > 0:
		fmt.Fprintf(&b, "\n  not shown: %s under here you hold no Grant to read", c.hiddenWords())
	}
	open, err := store.OpenThreadsUnder(ctx, tx.Conn, folder)
	if err != nil {
		return answer.Answer{}, err
	}
	for _, t := range c.tables {
		n, err := store.OpenThreadsOnTable(ctx, tx.Conn, t.name)
		if err != nil {
			return answer.Answer{}, err
		}
		open += n
	}
	if open > 0 && folder != "" {
		on := folder
		if isArea {
			on = area.Name
		}
		fmt.Fprintf(&b, "\n  comments: %d open · comment op=list on=%s", open, on)
	}
	if folder == store.AreaGuests+"/" {
		roster, err := v.guestRoster(ctx)
		if err != nil {
			return answer.Answer{}, err
		}
		b.WriteString(roster)
	}
	tx.Count(obs.Counts{RowsReturned: int64(len(page))})

	a := answer.Answer{Body: b.String(), Where: pl.String()}
	if ask != nil {
		a.Next = append(a.Next, *ask)
	}
	for i := 0; i < len(page) && i < 2; i++ {
		a.Next = append(a.Next, answer.C("look", "", "at", page[i].name))
	}
	if c.notes > 0 {
		a.Next = append(a.Next, answer.C("note", "list", "folder", folderArg(folder)))
	}
	if c.docs > 0 {
		a.Next = append(a.Next, answer.C("doc", "list", "folder", folderArg(folder)))
	}
	if folder != "" && tx.May(grants.Write, grants.Item(folder+"x")) {
		a.Next = append(a.Next, answer.C("note", "write", "path", folder+"…", "body", "…"))
	}
	return a, nil
}

// entries groups the notes and docs directly in folder: subfolders, runs
// of items sharing a name pattern, and single items.
func (v *viewer) entries(folder string, things []thing) []entry {
	type agg struct {
		notes, docs int
		last        thing
	}
	sub := map[string]*agg{}
	var direct []thing
	for _, n := range things {
		rest := n.path[len(folder):]
		seg, _, nested := strings.Cut(rest, "/")
		if !nested {
			direct = append(direct, n)
			continue
		}
		a := sub[seg]
		if a == nil {
			a = &agg{}
			sub[seg] = a
		}
		if n.kind == "doc" {
			a.docs++
		} else {
			a.notes++
		}
		if newer(n, a.last) {
			a.last = n
		}
	}
	var out []entry
	for seg, a := range sub {
		var count []string
		if a.notes > 0 {
			count = append(count, answer.Count(a.notes, "note"))
		}
		if a.docs > 0 {
			count = append(count, answer.Count(a.docs, "doc"))
		}
		out = append(out, entry{
			name:   folder + seg + "/",
			facts:  fmt.Sprintf("%s · latest %s, %s", strings.Join(count, ", "), a.last.path[len(folder)+len(seg)+1:], answer.Ago(v.tx.Now, a.last.updated)),
			latest: a.last.updated,
			things: a.notes + a.docs,
		})
	}
	byPattern := map[string][]thing{}
	for _, n := range direct {
		p := n.kind + " " + pattern(n.path[len(folder):])
		byPattern[p] = append(byPattern[p], n)
	}
	for p, ns := range byPattern {
		kind, p, _ := strings.Cut(p, " ")
		if len(ns) >= groupAt && p != ns[0].path[len(folder):] {
			last := ns[0]
			for _, n := range ns {
				if newer(n, last) {
					last = n
				}
			}
			out = append(out, entry{
				name:   last.path,
				facts:  fmt.Sprintf("the latest of %d %ss named %s · %s", len(ns), kind, p, answer.Ago(v.tx.Now, last.updated)),
				latest: last.updated,
				things: len(ns),
			})
			continue
		}
		for _, n := range ns {
			out = append(out, entry{name: n.path, facts: n.facts, latest: n.updated, things: 1})
		}
	}
	sortEntries(out)
	return out
}

// sortEntries puts a folder's things in alphabetical order, as a bot
// reading a listing page by page expects; the folder's line says what
// changed last. Most recent first put a folder of dated notes in an order
// that moved under the reader between pages.
func sortEntries(out []entry) {
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
}

func (v *viewer) noteFacts(n store.NoteInfo) string {
	s := fmt.Sprintf("note · v%d · %s · changed by %s %s", n.Version, answer.Lines(n.Lines), v.people.Who(v.tx, n.Author), answer.Ago(v.tx.Now, n.UpdatedAt))
	if n.Title != "" {
		s += " · " + fmt.Sprintf("%q", answer.Clip(n.Title, 50))
	}
	return s
}

func newer(a, b thing) bool {
	if b.path == "" || a.updated.After(b.updated) {
		return true
	}
	return a.updated.Equal(b.updated) && a.path > b.path
}

func latestThing(ts []thing) *thing {
	var out *thing
	for i := range ts {
		if out == nil || newer(ts[i], *out) {
			out = &ts[i]
		}
	}
	return out
}

// areaOf finds the area whose folder is exactly folder.
func areaOf(ctx context.Context, conn *sql.Conn, folder string) (store.Area, bool, error) {
	areas, err := store.Areas(ctx, conn)
	if err != nil {
		return store.Area{}, false, err
	}
	for _, a := range areas {
		if a.Folder == folder && !a.Archived {
			return a, true, nil
		}
	}
	return store.Area{}, false, nil
}

// folderArg is a folder as a note op=list call writes it.
func folderArg(f string) string {
	if f == "" {
		return "/"
	}
	return f
}

// coveredLine says how much of the folder the page shows. A line can stand
// for a subfolder or a group of like-named notes; then the count of lines
// alone read as "1 of 1 things" for a folder of 6 notes, so both are
// given.
func coveredLine(page, all []entry) string {
	shown, total := 0, 0
	for _, e := range page {
		shown += e.things
	}
	for _, e := range all {
		total += e.things
	}
	if total == len(all) {
		return fmt.Sprintf("covered: %d of %d things here", len(page), len(all))
	}
	return fmt.Sprintf("covered: %d of %d lines here, standing for %d of the %d things under this folder (a subfolder or a group of like-named notes is one line)",
		len(page), len(all), shown, total)
}
