package watch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// noteHistory writes the headline and rolled-up history of a note path.
// found is false when no live note is there.
func noteHistory(ctx context.Context, tx *workspace.Tx, people *roster.People, b *strings.Builder, path string) (bool, error) {
	n, err := store.NoteInfoByPath(ctx, tx.Conn, path)
	if obs.CodeOf(err) == obs.NotFound {
		fmt.Fprintf(b, "watch op=item: %s · no live note at this path", path)
		if gone, err := store.RemovedNoteByPath(ctx, tx.Conn, path); err == nil {
			fmt.Fprintf(b, " · a note here was removed %s by %s (note op=restore path=%s brings it back)", ago(tx.Now, gone.UpdatedAt), people.Name(gone.Author), path)
		} else if obs.CodeOf(err) != obs.NotFound {
			return false, err
		}
		return false, docLine(ctx, tx, people, b, path)
	}
	if err != nil {
		return false, err
	}
	fmt.Fprintf(b, "watch op=item: %s · note · version %d · %s, %s · changed %s by %s", path, n.Version, size(int64(n.Bytes)),
		answer.Lines(n.Lines), ago(tx.Now, n.UpdatedAt), people.Name(n.Author))
	rows, err := tx.Conn.QueryContext(ctx,
		`SELECT author, event, count(*) FROM v_note_versions WHERE note_id = ? GROUP BY 1, 2 ORDER BY 1, 2`, n.ID)
	if err != nil {
		return false, obs.E(obs.Internal, "count note versions", err)
	}
	defer rows.Close()
	byAuthor, byEvent := map[string]int64{}, map[string]int64{}
	var authors, events []string
	var total int64
	for rows.Next() {
		var who, event string
		var k int64
		if err := rows.Scan(&who, &event, &k); err != nil {
			return false, obs.E(obs.Internal, "read note versions", err)
		}
		if _, ok := byAuthor[who]; !ok {
			authors = append(authors, who)
		}
		if _, ok := byEvent[event]; !ok {
			events = append(events, event)
		}
		byAuthor[who] += k
		byEvent[event] += k
		total += k
	}
	if err := rows.Err(); err != nil {
		return false, obs.E(obs.Internal, "count note versions", err)
	}
	var a, e []string
	for _, who := range authors {
		a = append(a, fmt.Sprintf("%s %d", people.Name(who), byAuthor[who]))
	}
	for _, ev := range events {
		e = append(e, fmt.Sprintf("%s %d", ev, byEvent[ev]))
	}
	fmt.Fprintf(b, "\n  history: %s by %s (%s) · %s · first %s", count(total, "version"), count(int64(len(authors)), "author"),
		capJoin(a, 5), strings.Join(e, ", "), stamp(n.CreatedAt, tx.Now))
	return true, nil
}

// docLine says what doc is at a path.
func docLine(ctx context.Context, tx *workspace.Tx, people *roster.People, b *strings.Builder, path string) error {
	var typ, author, updated string
	var sz, version int64
	err := tx.Conn.QueryRowContext(ctx, `SELECT type, size, version, author, updated_at FROM v_docs WHERE path = ? AND removed = 0`, path).
		Scan(&typ, &sz, &version, &author, &updated)
	if err != nil {
		return nil // no doc there either; the headline already says so
	}
	t, _ := store.ParseTime(updated)
	fmt.Fprintf(b, "\n  a doc is here: %s · %s · version %d · changed %s by %s", typ, size(sz), version, ago(tx.Now, t), people.Name(author))
	return nil
}

// tableHistory writes the headline and history of a bot-made table.
func tableHistory(ctx context.Context, tx *workspace.Tx, people *roster.People, b *strings.Builder, name string) error {
	rec, found, err := store.TableRecordByName(ctx, tx.Conn, name)
	if err != nil {
		return err
	}
	exists, err := store.TableExists(ctx, tx.Conn, name)
	if err != nil {
		return err
	}
	state := "table"
	if !exists {
		state = "table, no longer in the file"
	}
	fmt.Fprintf(b, "watch op=item: table %s · %s", name, state)
	if exists {
		rows, err := scalar(ctx, tx.Conn, "count a table's rows", "SELECT count(*) FROM "+sqlquote.Ident(name))
		if err != nil {
			return err
		}
		b.WriteString(" · " + count(rows, "row"))
	}
	if found {
		area := rec.Area
		if area == "" {
			area = "no area"
		} else {
			area = "area " + area
		}
		fmt.Fprintf(b, " · %s · made %s by %s", area, ago(tx.Now, rec.CreatedAt), people.Name(rec.CreatedBy))
		if rec.Description != "" {
			b.WriteString("\n  description: " + answer.Clip(rec.Description, 120))
		} else {
			b.WriteString("\n  description: none written")
		}
	}
	var changes, changers int64
	var last string
	if err := tx.Conn.QueryRowContext(ctx, `SELECT count(*), count(DISTINCT principal_id), coalesce(max(at), '') FROM v_row_changes WHERE tbl = ?`, name).
		Scan(&changes, &changers, &last); err != nil {
		return obs.E(obs.Internal, "count row changes", err)
	}
	shapes, err := scalar(ctx, tx.Conn, "count shape changes", `SELECT count(*) FROM v_schema_changes WHERE tbl = ?`, name)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  history: %s by %s · %s", count(changes, "row change"), count(changers, "caller"), count(shapes, "change"))
	b.WriteString(" of shape")
	if last != "" {
		if t, err := store.ParseTime(last); err == nil {
			b.WriteString(" · last row change " + ago(tx.Now, t))
		}
	}
	return nil
}

// folderOfPlace is the folder a folder or area target stands for.
func folderOfPlace(ctx context.Context, tx *workspace.Tx, pl place) (string, error) {
	if pl.target.Kind == grants.KindArea {
		a, err := store.AreaByName(ctx, tx.Conn, pl.target.Name)
		if err != nil {
			return "", err
		}
		return a.Folder, nil
	}
	return pl.target.Name, nil
}

// folderHistory writes the headline of a folder or area and what changed
// under it lately.
func folderHistory(ctx context.Context, tx *workspace.Tx, people *roster.People, b *strings.Builder, pl place, folder string) error {
	var c cond
	c.add("removed = 0")
	c.prefix("path", folder)
	var notes, bytes int64
	var last string
	if err := tx.Conn.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(length(CAST(body AS BLOB))), 0), coalesce(max(updated_at), '') FROM v_notes`+c.where(), c.args...).
		Scan(&notes, &bytes, &last); err != nil {
		return obs.E(obs.Internal, "count notes under a folder", err)
	}
	fmt.Fprintf(b, "watch op=item: %s · %s, %s", pl.label, count(notes, "note"), size(bytes))
	if last != "" {
		t, err := store.ParseTime(last)
		if err != nil {
			return err
		}
		b.WriteString(" · last change " + ago(tx.Now, t))
	}
	docs, docBytes, err := docsUnder(ctx, tx, folder)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, " · %s, %s", count(docs, "doc"), size(docBytes))
	var vc cond
	vc.prefix("path", folder)
	vc.add("created_at >= ?", store.FormatTime(tx.Now.Add(-recentDays*24*time.Hour)))
	rows, err := tx.Conn.QueryContext(ctx, `SELECT author, count(*) FROM v_note_versions`+vc.where()+` GROUP BY 1 ORDER BY 2 DESC, 1`, vc.args...)
	if err != nil {
		return obs.E(obs.Internal, "count recent versions under a folder", err)
	}
	defer rows.Close()
	var who []string
	var total int64
	for rows.Next() {
		var id string
		var k int64
		if err := rows.Scan(&id, &k); err != nil {
			return obs.E(obs.Internal, "read recent versions", err)
		}
		who = append(who, fmt.Sprintf("%s %d", people.Name(id), k))
		total += k
	}
	if err := rows.Err(); err != nil {
		return obs.E(obs.Internal, "count recent versions under a folder", err)
	}
	fmt.Fprintf(b, "\n  last %d days: %s of notes under it, by %s", recentDays, count(total, "new version"), orNone(capJoin(who, 5)))
	return nil
}

// docsUnder counts live docs under a folder.
func docsUnder(ctx context.Context, tx *workspace.Tx, folder string) (n, bytes int64, err error) {
	var c cond
	c.add("removed = 0")
	c.prefix("path", folder)
	err = tx.Conn.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size), 0) FROM v_docs`+c.where(), c.args...).Scan(&n, &bytes)
	if err != nil {
		return 0, 0, obs.E(obs.Internal, "count docs under a folder", err)
	}
	return n, bytes, nil
}
