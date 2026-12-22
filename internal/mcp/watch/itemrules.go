package watch

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// rulesAndDeclarations writes the Rules that apply to a place and the
// declarations made against what is there.
func rulesAndDeclarations(ctx context.Context, tx *workspace.Tx, people *roster.People, b *strings.Builder, pl place) error {
	inForce, areas, err := rulesIn(ctx, tx)
	if err != nil {
		return err
	}
	var applying []string
	var dc cond
	switch pl.target.Kind {
	case grants.KindItem:
		dc.add("item = ?", pl.target.Name)
	case grants.KindTable:
		dc.add("item = ?", pl.target.Name)
	default:
		folder, err := folderOfPlace(ctx, tx, pl)
		if err != nil {
			return err
		}
		dc.prefix("item", folder)
	}
	for _, r := range inForce {
		if appliesTo(r, pl, areas) {
			applying = append(applying, fmt.Sprintf("Rule %d on %s (%s)", r.ID, r.On, r.Requires()))
		}
	}
	fmt.Fprintf(b, "\n  Rules that apply (%d): %s", len(applying), orNone(capJoin(applying, 4)))
	var n int64
	var last, lastWho, lastReason string
	err = tx.Conn.QueryRowContext(ctx,
		`SELECT count(*), coalesce(max(at), ''),
		        coalesce((SELECT principal_id FROM v_declarations`+dc.where()+` ORDER BY at DESC, id DESC LIMIT 1), ''),
		        coalesce((SELECT reason FROM v_declarations`+dc.where()+` ORDER BY at DESC, id DESC LIMIT 1), '')
		 FROM v_declarations`+dc.where(), append(append(append([]any{}, dc.args...), dc.args...), dc.args...)...).
		Scan(&n, &last, &lastWho, &lastReason)
	if err != nil {
		return obs.E(obs.Internal, "count declarations on an item", err)
	}
	if n == 0 {
		b.WriteString("\n  declarations: none: no Rule was broken on purpose here")
		return nil
	}
	t, err := store.ParseTime(last)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  declarations: %s, last %s by %s: %s", num(n), ago(tx.Now, t), people.Name(lastWho), quoteClip(lastReason, 80))
	return nil
}

// appliesTo reports whether a Rule is checked on writes to the place, or,
// for a folder, on writes to anything under it.
func appliesTo(r rules.Rule, pl place, areas []rules.Area) bool {
	switch pl.target.Kind {
	case grants.KindItem:
		return rules.Applies(r, pl.target.Name, areas)
	case grants.KindTable:
		return r.On.Kind == rules.OnTable && r.On.Name == pl.target.Name
	case grants.KindArea:
		if r.On.Kind == rules.OnArea && r.On.Name == pl.target.Name {
			return true
		}
	}
	folder := pl.target.Name
	if pl.target.Kind == grants.KindArea {
		for _, a := range areas {
			if a.Name == pl.target.Name {
				folder = a.Folder
			}
		}
	}
	return rules.Applies(r, folder, areas) || (r.On.Kind == rules.OnFolder && strings.HasPrefix(r.On.Name, folder))
}

// referrersOf writes which notes refer to a path, a table or one of its
// rows, from the references stored with every write.
func referrersOf(ctx context.Context, tx *workspace.Tx, b *strings.Builder, path string) error {
	rows, err := tx.Conn.QueryContext(ctx,
		`SELECT DISTINCT n.path FROM v_refs r JOIN v_notes n ON n.id = r.note_id AND n.version = r.version
		 WHERE r.sigil = '#' AND n.removed = 0 AND (r.name = ? OR r.to_kind = 'table' AND r.to_key = ?
		       OR r.to_kind = 'row' AND instr(r.to_key, ?) = 1) ORDER BY n.path`, path, path, path+"/")
	if err != nil {
		return obs.E(obs.Internal, "list references to an item", err)
	}
	defer rows.Close()
	var from []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return obs.E(obs.Internal, "read references to an item", err)
		}
		from = append(from, p)
	}
	if err := rows.Err(); err != nil {
		return obs.E(obs.Internal, "list references to an item", err)
	}
	fmt.Fprintf(b, "\n  referred to by (%d): %s", len(from), orNone(capJoin(from, 5)))
	return nil
}

// rulesIn is every Rule in force and the areas the checker places them by.
func rulesIn(ctx context.Context, tx *workspace.Tx) ([]rules.Rule, []rules.Area, error) {
	inForce, err := rules.InForce(ctx, tx.Conn)
	if err != nil {
		return nil, nil, err
	}
	areas, err := rules.Areas(ctx, tx.Conn)
	return inForce, areas, err
}

// lineageOf writes how many sources a note, doc or table declares and how
// many items were made from it, from v_links.
func lineageOf(ctx context.Context, tx *workspace.Tx, b *strings.Builder, kind, name string) error {
	key := name
	switch kind {
	case "note":
		n, err := store.NoteInfoByPath(ctx, tx.Conn, name)
		if obs.CodeOf(err) == obs.NotFound {
			d, err := store.DocInfoByPath(ctx, tx.Conn, name)
			if obs.CodeOf(err) == obs.NotFound {
				return nil
			}
			if err != nil {
				return err
			}
			kind, key = "doc", fmt.Sprint(d.ID)
			break
		}
		if err != nil {
			return err
		}
		key = fmt.Sprint(n.ID)
	}
	var from, to int64
	if err := tx.Conn.QueryRowContext(ctx,
		`SELECT coalesce(sum(from_kind = ? AND from_key = ?), 0), coalesce(sum(to_kind = ? AND to_key = ?), 0) FROM v_links
		 WHERE (from_kind = ? AND from_key = ?) OR (to_kind = ? AND to_key = ?)`,
		kind, key, kind, key, kind, key, kind, key).Scan(&from, &to); err != nil {
		return obs.E(obs.Internal, "count lineage of an item", err)
	}
	fmt.Fprintf(b, "\n  lineage: %s declared · %s made from it", count(from, "source"), count(to, "item"))
	return nil
}
