package watch

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// use is how often one principal's allowed calls were decided by one
// Grant in one mode, from the deciding sources the trail keeps (v_log.via).
type use struct {
	who     string
	grantID int64
	mode    string
	n       int64
}

// usesSince reads every allowed read and write of the given principals
// since a time that a Grant decided, by Grant and mode. nil ids means
// everyone. A use is counted for the Grant that allowed it, not for every
// Grant that would have, so "unused" is exact.
func usesSince(ctx context.Context, tx *workspace.Tx, ids []string, since time.Time) ([]use, error) {
	var c cond
	c.add("at >= ?", store.FormatTime(since))
	c.add("outcome = 'ok'")
	c.add("mode IN ('read', 'write')")
	c.add("instr(via, 'grant:') > 0")
	if ids != nil {
		c.in("principal_id", ids)
	}
	rows, err := tx.Conn.QueryContext(ctx,
		`SELECT coalesce(principal_id, ''), via, mode, count(*) FROM v_log`+c.where()+` GROUP BY 1, 2, 3`, c.args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "count uses of Grants", err)
	}
	defer rows.Close()
	var out []use
	for rows.Next() {
		var who, via, mode string
		var n int64
		if err := rows.Scan(&who, &via, &mode, &n); err != nil {
			return nil, obs.E(obs.Internal, "read uses of Grants", err)
		}
		for _, src := range strings.Fields(via) {
			if id, ok := strings.CutPrefix(src, "grant:"); ok {
				if gid, err := strconv.ParseInt(id, 10, 64); err == nil {
					out = append(out, use{who: who, grantID: gid, mode: mode, n: n})
				}
			}
		}
	}
	return out, rows.Err()
}

// grantUse is how a Grant was used by the bots it reaches.
type grantUse struct {
	reads, writes int64
	by            map[string]bool
}

// usedBy counts the uses a Grant decided among the calls of the bots it
// reaches.
func usedBy(g store.Grant, reach map[string]bool, uses []use) grantUse {
	u := grantUse{by: map[string]bool{}}
	for _, x := range uses {
		if x.grantID != g.ID || !reach[x.who] {
			continue
		}
		u.by[x.who] = true
		if x.mode == store.ModeWrite {
			u.writes += x.n
		} else {
			u.reads += x.n
		}
	}
	return u
}

// areaIndex is every area by name, archived ones included.
func areaIndex(ctx context.Context, tx *workspace.Tx) (map[string]store.Area, []store.Area, error) {
	list, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return nil, nil, err
	}
	m := make(map[string]store.Area, len(list))
	for _, a := range list {
		m[a.Name] = a
	}
	return m, list, nil
}

// grantOn is what a Grant is on, as calls write it.
func grantOn(g store.Grant) string { return grants.FromGrant(g).String() }
