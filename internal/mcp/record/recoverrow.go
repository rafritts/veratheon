package record

import (
	"context"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

var timeZero time.Time

// recoverRow puts one row back as it was at a time: the values the first
// change after that time found, or no row if that change added it. It is
// kept as the caller's change, so it can be undone.
func (s *session) recoverRow(ctx context.Context, rc recoverArgs) (answer.Answer, error) {
	k, ref, err := s.parseRowKey(ctx, rc.table, rc.row)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	since, total, err := store.RowKeyHistory(ctx, s.tx.Conn, rc.table, k.keys(), newKeyExpr(k.names),
		store.HistoryFilter{Since: rc.at}, 0, maxRewind)
	if err != nil {
		return answer.Answer{}, err
	}
	if total > len(since) {
		return refuseRecover("the row changed more times since then than one recovery follows"), nil
	}
	if len(since) == 0 {
		return answer.Answer{Body: rc.table + " row " + k.label() + " has no recorded change since " + when(rc.at) +
			": it is as it was then. Nothing was changed."}, nil
	}
	first := since[len(since)-1] // the oldest change after at
	then, err := decodeRow(first.Old)
	if err != nil {
		return answer.Answer{}, err
	}
	thenKey, err := decodeRow(first.Key)
	if err != nil {
		return answer.Answer{}, err
	}
	cols, err := readColumns(ctx, s.tx.Conn, rc.table)
	if err != nil {
		return answer.Answer{}, err
	}
	if then != nil && !sameColumns(cols, then.names) {
		return refuseRecover("the shape of " + rc.table + " has changed since then"), nil
	}
	// Where the row is now: under the key it was named by, if it is there.
	nowKey := &jsonRow{names: k.names, vals: make([]any, len(k.names))}
	var nowRow *jsonRow
	for _, key := range k.keys() {
		kr, err := decodeRow(key)
		if err != nil {
			return answer.Answer{}, err
		}
		names := make([]string, 0, len(cols))
		for _, c := range cols {
			if c.hidden == 0 {
				names = append(names, c.name)
			}
		}
		if nowRow, err = currentRow(ctx, s.tx.Conn, rc.table, kr, names); err != nil {
			return answer.Answer{}, err
		}
		if nowRow != nil {
			nowKey = kr
			break
		}
	}
	var q, what string
	var args []any
	t := sqlquote.Name(rc.table)
	switch {
	case then == nil && nowRow == nil:
		return answer.Answer{Body: rc.table + " row " + k.label() + " did not exist at " + when(rc.at) + " and does not now. Nothing was changed."}, nil
	case then == nil:
		where, wargs := keyWhere(nowKey)
		q, args, what = `DELETE FROM `+t+` WHERE `+where, wargs, "removed: it did not exist at "+when(rc.at)
	case nowRow == nil:
		names, vals := insertColumns(then, thenKey)
		q, args, what = `INSERT INTO `+t+` (`+strings.Join(names, ", ")+`) VALUES (`+marks(len(vals))+`)`, vals, "put back as it was at "+when(rc.at)
	default:
		sets := make([]string, len(then.names))
		for i, n := range then.names {
			sets[i] = sqlquote.Name(n) + " = ?"
		}
		where, wargs := keyWhere(nowKey)
		q, args, what = `UPDATE `+t+` SET `+strings.Join(sets, ", ")+` WHERE `+where, append(append([]any{}, then.vals...), wargs...),
			"set back to its values at "+when(rc.at)
	}
	a, err := s.newApplier(ctx, callLimit, maxCapturedBytes)
	if err != nil {
		return answer.Answer{}, err
	}
	defer a.close()
	res, err := a.exec(ctx, q, args...)
	if err != nil {
		_ = a.finish(ctx, false)
		return answer.Answer{}, err
	}
	if ref := rewindRefusal(rc.table, res); ref != nil {
		if rerr := a.finish(ctx, false); rerr != nil {
			return answer.Answer{Refusal: ref}, rerr
		}
		return answer.Answer{Refusal: ref}, nil
	}
	ex := a.ex
	if s.tx.DryRun {
		if err := a.finish(ctx, false); err != nil {
			return answer.Answer{}, err
		}
		return answer.Answer{Body: "dry run: nothing was changed. " + rc.table + " row " + k.label() + " would be " + what + "."}, nil
	}
	if err := a.finish(ctx, true); err != nil {
		return answer.Answer{}, err
	}
	if err := s.keepChange(ctx, ex, change{kind: store.ChangeRecover, op: "recover",
		statement: "recover " + rc.table + " row " + k.label() + " as of " + store.FormatTime(rc.at)}); err != nil {
		return answer.Answer{}, err
	}
	tables, err := byTable(ctx, s.tx.Conn, ex.changes, 1)
	if err != nil {
		return answer.Answer{}, err
	}
	return s.recoverAnswer(ctx, ex, "library recover  "+rc.table+" row "+k.label()+" as of "+when(rc.at),
		changedLine(ex, tables)+" · "+what, [][2]string{{"row history", plural(len(since), "change") + " to this row since then"}}, rc.table)
}
