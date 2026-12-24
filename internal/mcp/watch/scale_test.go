package watch_test

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/rules"
	"github.com/rafritts/veratheon/internal/store"
)

// The trail of a busy workspace: every op must answer it quickly and in
// a screen.
const (
	scaleRows  = 100_000
	scaleNotes = 2_000
	scaleDays  = 120
	// opBudget is how long one op may take on that trail. SQLite here is
	// Go code, which the race detector slows several times over.
	opBudget = 750 * time.Millisecond
	// timedRuns is how many times an op over the budget is run again
	// before the test fails.
	timedRuns = 3
)

// bigScene is newWorld with scaleRows of trail spread over scaleDays,
// scaleNotes notes, Rules, and declarations.
func bigScene(t *testing.T) *scene {
	s := newWorld(t)
	s.must(s.human, s.lib, "area", verb.Args{"name": "ops", "purpose": "Runbooks and incident notes."})
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		rnd := rand.New(rand.NewSource(7))
		ids := []string{store.TyrantID, store.HumanID}
		kinds := []string{string(store.KindAgent), string(store.KindHuman)}
		var paths []string
		for i := range scaleNotes {
			path := fmt.Sprintf("ops/team%02d/note-%04d", i%40, i)
			if i%2 == 0 {
				path = fmt.Sprintf("general/topic%02d/note-%04d", i%25, i)
			}
			at := now.Add(-time.Duration(rnd.Intn(scaleDays*24)) * time.Hour)
			if _, err := store.InsertNote(ctx, conn, path, "Note", strings.Repeat("line\n", 1+rnd.Intn(40)), ids[i%len(ids)], at); err != nil {
				return err
			}
			paths = append(paths, path)
		}
		rule, err := rules.Insert(ctx, conn, rules.Rule{On: rules.On{Kind: rules.OnFolder, Name: "ops/"}, Kind: rules.Title,
			Statement: "Every ops note has a title.", MadeBy: store.HumanID, MadeAt: now})
		if err != nil {
			return err
		}
		stmt, err := conn.PrepareContext(ctx, `INSERT INTO v_log (id, at, principal_id, caller_kind, verb, op, target, mode, outcome, code,
			duration_ms, rows_changed, rows_returned, missing, answer_bytes) VALUES (?, ?, ?, ?, 'note', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i := range scaleRows {
			at := now.Add(-time.Duration(rnd.Int63n(int64(scaleDays * 24 * time.Hour))))
			pick := 0
			if rnd.Intn(10) == 0 {
				pick = 1
			}
			who, kind, path := ids[pick], kinds[pick], paths[rnd.Intn(len(paths))]
			op, mode, outcome, code, missing, changed := "read", "read", "ok", "ok", "", 0
			switch r := rnd.Intn(100); {
			case r < 20:
				op, mode, changed = "write", "write", 1
			case r < 27:
				op, mode, outcome, code, missing = "write", "write", "refused", "rule_broken", fmt.Sprintf("Rule %d on folder ops/ (title)", rule.ID)
			case r < 28:
				outcome, code = "failed", "internal"
			}
			if _, err := stmt.ExecContext(ctx, fmt.Sprintf("log_%07d", i), store.FormatTime(at), who, kind, op, path, mode, outcome, code,
				rnd.Intn(40), changed, rnd.Intn(5), missing, 200+rnd.Intn(800)); err != nil {
				return err
			}
		}
		for i := range 500 {
			if _, err := rules.Declare(ctx, conn, rules.Declaration{RuleID: rule.ID, PrincipalID: ids[i%len(ids)],
				At: now.Add(-time.Duration(i) * time.Hour), Reason: "no title yet", ItemKind: "note", Item: paths[(i*2+1)%len(paths)],
				Version: 1, Verb: "note", Op: "write", Wrong: "no title"}); err != nil {
				return err
			}
		}
		return nil
	})
	return s
}

func TestEveryOpIsFastOnAHundredThousandRows(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a large trail")
	}
	s := bigScene(t)
	// Under the race detector SQLite, which is Go code here, runs some
	// forty times slower: the budget then measures the detector, so only
	// the answer sizes are checked.
	budget := opBudget
	cases := []struct {
		op   string
		args verb.Args
	}{
		{"overview", nil}, {"digest", verb.Args{"since": "7d"}}, {"tree", verb.Args{"depth": 3}}, {"structure", nil},
		{"log", nil}, {"log", verb.Args{"who": "@tyrant", "page": 5}}, {"log", verb.Args{"target": "ops/"}},
		{"refusals", verb.Args{"since": "30d"}}, {"stats", nil}, {"stats", verb.Args{"who": "@tyrant"}}, {"now", nil},
		{"item", verb.Args{"at": "ops/"}}, {"item", verb.Args{"at": "ops/team01/note-0001"}},
		{"declarations", nil}, {"stale", nil}, {"health", nil},
	}
	for _, c := range cases {
		// The best of up to timedRuns is compared to the budget: one slow
		// run on a shared runner is noise, while an op gone quadratic or
		// unbounded is slow on every run.
		var text string
		var runs []time.Duration
		best := time.Duration(1<<63 - 1)
		for len(runs) < timedRuns && best > budget {
			start := time.Now()
			answer := s.must(s.tyrant, s.watch, c.op, c.args).Render()
			took := time.Since(start)
			if text == "" {
				text = answer
			}
			runs = append(runs, took.Round(time.Millisecond))
			best = min(best, took)
		}
		t.Logf("watch op=%-12s %v: %6d bytes in %v", c.op, c.args, len(text), runs)
		if !raceOn && best > budget {
			t.Errorf("watch op=%s %v took %v on each of %d runs, over %v", c.op, c.args, runs, len(runs), budget)
		}
		if len(text) > maxAnswer {
			t.Errorf("watch op=%s %v answered %d bytes, over %d:\n%s", c.op, c.args, len(text), maxAnswer, text)
		}
	}
}

// Folding the trail keeps every total stats shows: the same figures before
// and after, in total and per caller.
func TestStatsAreIdenticalAcrossTheFold(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a large trail")
	}
	s := bigScene(t)
	queries := []verb.Args{nil, {"who": "@tyrant"}, {"who": "@human"}}
	var before []string
	for _, q := range queries {
		before = append(before, totals(s.w(s.tyrant, "stats", q)))
	}
	var folded int64
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if _, err := conn.ExecContext(ctx, `DELETE FROM v_meta WHERE key = ?`, store.MetaLogFolded); err != nil {
			return err
		}
		var err error
		folded, err = store.FoldLog(ctx, conn, now, 24*time.Hour)
		return err
	})
	if folded < scaleRows/10 {
		t.Fatalf("the fold removed only %d rows; the test needs days older than 90", folded)
	}
	for i, q := range queries {
		text := s.w(s.tyrant, "stats", q)
		has(t, text, "folded into daily totals")
		if got := totals(text); got != before[i] {
			t.Errorf("stats %v changed across the fold:\n--- before\n%s\n--- after\n%s", q, before[i], got)
		}
	}
}

// totals keeps the lines of a stats answer that must survive a fold: the
// headline, the counts, rows, answer sizes, the averages and slowest, and
// every caller's line. The provenance line, the median and the busiest
// hours come from the detail alone, and say so.
func totals(text string) string {
	var keep []string
	for _, l := range strings.Split(text, "\n") {
		switch {
		case strings.Contains(l, "from the detail"), strings.HasPrefix(l, "next:"):
			if i := strings.Index(l, "; median"); i > 0 {
				keep = append(keep, l[:i])
			}
		case strings.Contains(l, "last call"):
			keep = append(keep, l[:strings.Index(l, " · last call")])
		default:
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
}
