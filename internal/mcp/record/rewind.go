package record

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/membudget"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Rewinding a table: every change row history recorded after a time, taken
// back newest first, leaves the table as it was then. It holds only while
// the shape has not changed since and row history was on throughout.

// maxRewind is the most row changes one recovery takes back.
const maxRewind = 200000

// holdHistory takes from the machine's memory budget what reading row
// history back holds: about 3.5 times its size, measured (19 MiB of
// history held 66 MiB live while an undo was planned), so 4 times, and the
// rest of the call. The rows are held while the undo or recovery runs.
func holdHistory(ctx context.Context, size func() (int64, error)) (func(), error) {
	n, err := size()
	if err != nil {
		return nil, err
	}
	return membudget.Machine.Take(ctx, 4*n+4<<20, historyWait, "row history read back")
}

// historyTooLarge ends the refusal of an undo or a recovery whose history
// could never fit.
const historyTooLarge = "Nothing was changed. Change the rows back with SQL instead, in parts if need be " +
	"(after a load into an empty table, DELETE FROM the table); a dropped table comes back from its marked copy."

// historyWait is how long an undo or a recovery waits for memory.
const historyWait = 5 * time.Second

// rewindStep is one statement taking back one recorded row change.
type rewindStep struct {
	q    string
	args []any
}

// rewindSteps are the statements that take back changes (newest first) on
// table, which may be a copy of the table the changes were recorded on.
func rewindSteps(table string, changes []store.RowChange) ([]rewindStep, error) {
	t := sqlquote.Name(table)
	out := make([]rewindStep, 0, len(changes))
	for _, c := range changes {
		key, err := decodeRow(c.Key)
		if err != nil {
			return nil, err
		}
		old, err := decodeRow(c.Old)
		if err != nil {
			return nil, err
		}
		nw, err := decodeRow(c.New)
		if err != nil {
			return nil, err
		}
		switch c.Op {
		case "insert":
			where, args := keyWhere(key)
			out = append(out, rewindStep{q: `DELETE FROM ` + t + ` WHERE ` + where, args: args})
		case "delete":
			names, vals := insertColumns(old, key)
			out = append(out, rewindStep{q: `INSERT INTO ` + t + ` (` + strings.Join(names, ", ") + `) VALUES (` + marks(len(vals)) + `)`, args: vals})
		default:
			sets := make([]string, len(old.names))
			for i, n := range old.names {
				sets[i] = sqlquote.Name(n) + " = ?"
			}
			where, kargs := keyWhere(keyOfRow(key.names, nw, key))
			out = append(out, rewindStep{q: `UPDATE ` + t + ` SET ` + strings.Join(sets, ", ") + ` WHERE ` + where,
				args: append(append([]any{}, old.vals...), kargs...)})
		}
	}
	return out, nil
}

// rewindable says why a table cannot be rebuilt as of at from row history,
// or "" when it can. upTo bounds the changes considered (a dropped table's
// last moment); zero means now.
func (s *session) rewindable(ctx context.Context, table string, at, upTo time.Time) (string, error) {
	shapes, err := store.ShapeChangesSince(ctx, s.tx.Conn, table, at)
	if err != nil {
		return "", err
	}
	for _, sh := range shapes {
		if !upTo.IsZero() && !sh.At.Before(upTo) {
			break
		}
		return fmt.Sprintf("the shape of %s changed at %s (%s), after the time asked for; row history cannot rebuild across a change of shape. "+
			"Ask for a time after it, or the human can restore a retained copy of the workspace from before it",
			table, when(sh.At), strings.ReplaceAll(sh.Kind, "_", " ")), nil
	}
	on, err := store.TableHistoryOn(ctx, s.tx.Conn, table)
	if err != nil {
		return "", err
	}
	if !on {
		return "row history is off for " + table + ", so its past rows were not recorded", nil
	}
	if s.tx.Now.Sub(at) > store.HistoryKept {
		return "row history is kept 90 days, and " + when(at) + " is older than that", nil
	}
	return "", nil
}

// changesSince are the row changes to take back, newest first.
func (s *session) changesSince(ctx context.Context, table string, at, upTo time.Time) ([]store.RowChange, *string, error) {
	list, err := store.RowChangesSince(ctx, s.tx.Conn, table, at, maxRewind+1)
	if err != nil {
		return nil, nil, err
	}
	if len(list) > maxRewind {
		why := fmt.Sprintf("more than %s rows of %s changed since then, more than one recovery takes back", count(maxRewind), table)
		return nil, &why, nil
	}
	if upTo.IsZero() {
		return list, nil, nil
	}
	out := list[:0]
	for _, c := range list {
		if !c.At.After(upTo) {
			out = append(out, c)
		}
	}
	return out, nil, nil
}

// confirmCode is the code that applies an in-place recovery: it changes
// whenever the table's history does, so it applies exactly what the
// preview showed.
func confirmCode(ws, caller, table string, at time.Time, changes []store.RowChange) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%d", ws, caller, table, store.FormatTime(at), len(changes))
	if len(changes) > 0 {
		fmt.Fprintf(h, "\x00%d", changes[0].ID)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// renamedCreate is a CREATE TABLE or CREATE INDEX statement with the name
// it creates replaced, and for an index the table it is on.
func renamedCreate(sql, name, onTable string) (string, error) {
	toks := tokenize(sql)
	type cut struct {
		at, end int
		with    string
	}
	var cuts []cut
	for i := 0; i < len(toks); i++ {
		switch toks[i].upper() {
		case "TABLE", "INDEX":
			j := i + 1
			if j+2 < len(toks) && toks[j].upper() == "IF" {
				j += 3
			}
			if j < len(toks) && len(cuts) == 0 {
				cuts = append(cuts, cut{toks[j].start, toks[j].start + len(toks[j].text), sqlquote.Name(name)})
			}
		case "ON":
			if onTable != "" && len(cuts) == 1 && i+1 < len(toks) {
				cuts = append(cuts, cut{toks[i+1].start, toks[i+1].start + len(toks[i+1].text), sqlquote.Name(onTable)})
			}
		}
	}
	if len(cuts) == 0 || (onTable != "" && len(cuts) != 2) {
		return "", obs.E(obs.Internal, "find the name in a CREATE statement", nil)
	}
	out := sql
	for i := len(cuts) - 1; i >= 0; i-- {
		out = out[:cuts[i].at] + cuts[i].with + out[cuts[i].end:]
	}
	return out, nil
}
