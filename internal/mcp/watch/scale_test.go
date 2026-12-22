package watch_test

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// The trail of a busy workspace: every op must answer it quickly and in
// a screen.
const (
	scaleRows  = 100_000
	scaleBots  = 30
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
// scaleBots bots, scaleNotes notes, Grants, desk requests and declarations.
func bigScene(t *testing.T) *scene {
	s := newWorld(t)
	s.must(s.keeper, s.lib, "area", verb.Args{"name": "ops", "purpose": "Runbooks and incident notes."})
	s.must(s.keeper, s.lib, "group", verb.Args{"name": "crew", "purpose": "Bots that run operations."})
	s.must(s.keeper, s.lib, "grant", verb.Args{"who": "@crew", "level": "read", "on": "area ops"})
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		rnd := rand.New(rand.NewSource(7))
		var ids []string
		for i := range scaleBots {
			p := store.Principal{ID: fmt.Sprintf("p_bot%02d", i), Name: fmt.Sprintf("bot%02d", i), Kind: store.KindBot, Rank: store.RankWorking,
				CreatedAt: now.Add(-scaleDays * 24 * time.Hour)}
			if err := store.InsertPrincipal(ctx, conn, p); err != nil {
				return err
			}
			if i%3 == 0 {
				if err := store.AddMember(ctx, conn, "crew", p.ID, now); err != nil {
					return err
				}
			}
			ids = append(ids, p.ID)
		}
		var paths []string
		for i := range scaleNotes {
			path := fmt.Sprintf("ops/team%02d/note-%04d", i%40, i)
			if i%2 == 0 {
				path = fmt.Sprintf("general/topic%02d/note-%04d", i%25, i)
			}
			at := now.Add(-time.Duration(rnd.Intn(scaleDays*24)) * time.Hour)
			if _, err := store.InsertNote(ctx, conn, path, "Note", strings.Repeat("line\n", 1+rnd.Intn(40)), ids[i%scaleBots], at); err != nil {
				return err
			}
			paths = append(paths, path)
		}
		rule, err := rules.Insert(ctx, conn, rules.Rule{On: rules.On{Kind: rules.OnFolder, Name: "ops/"}, Kind: rules.Title,
			Statement: "Every ops note has a title.", MadeAt: now})
		if err != nil {
			return err
		}
		stmt, err := conn.PrepareContext(ctx, `INSERT INTO v_log (id, at, principal_id, caller_kind, rank, verb, op, target, mode, outcome, code,
			duration_ms, rows_changed, rows_returned, override, missing, answer_bytes) VALUES (?, ?, ?, 'bot', 'working', 'note', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i := range scaleRows {
			at := now.Add(-time.Duration(rnd.Int63n(int64(scaleDays * 24 * time.Hour))))
			who, path := ids[rnd.Intn(scaleBots)], paths[rnd.Intn(len(paths))]
			op, mode, outcome, code, missing, changed := "read", "read", "ok", "ok", "", 0
			switch r := rnd.Intn(100); {
			case r < 20:
				op, mode, changed = "write", "write", 1
			case r < 27:
				op, mode, outcome, code, missing = "write", "write", "refused", "no_write_grant", "write on "+path[:strings.LastIndex(path, "/")+1]
			case r < 28:
				outcome, code = "failed", "internal"
			}
			override := 0
			if rnd.Intn(50) == 0 {
				override = 1
			}
			if _, err := stmt.ExecContext(ctx, fmt.Sprintf("log_%07d", i), store.FormatTime(at), who, op, path, mode, outcome, code,
				rnd.Intn(40), changed, rnd.Intn(5), override, missing, 200+rnd.Intn(800)); err != nil {
				return err
			}
		}
		for i := range 500 {
			if _, err := rules.Declare(ctx, conn, rules.Declaration{RuleID: rule.ID, PrincipalID: ids[i%scaleBots],
				At: now.Add(-time.Duration(i) * time.Hour), Reason: "no title yet", ItemKind: "note", Item: paths[(i*2+1)%len(paths)],
				Version: 1, Verb: "note", Op: "write", Wrong: "no title"}); err != nil {
				return err
			}
		}
		for i := range 40 {
			if _, err := store.FileDesk(ctx, conn, store.DeskRequest{FiledBy: ids[i%scaleBots], Ask: "I need the Grant", WantLevel: "write",
				WantOn: "ops/", FiledAt: now.Add(-time.Duration(i) * 24 * time.Hour)}); err != nil {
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
		{"log", nil}, {"log", verb.Args{"bot": "@bot07", "page": 5}}, {"log", verb.Args{"target": "ops/"}},
		{"refusals", verb.Args{"since": "30d"}}, {"stats", nil}, {"stats", verb.Args{"group": "crew"}}, {"now", nil},
		{"bot", verb.Args{"bot": "@bot03"}}, {"item", verb.Args{"at": "ops/"}}, {"item", verb.Args{"at": "ops/team01/note-0001"}},
		{"grants", nil}, {"grants", verb.Args{"at": "ops/team01/note-0001"}}, {"grants", verb.Args{"bot": "@bot03"}},
		{"declarations", nil}, {"stale", nil}, {"health", nil},
		{"can", verb.Args{"bot": "@bot04", "call": "note op=write path=ops/x"}},
	}
	for _, c := range cases {
		// The best of up to timedRuns is compared to the budget: one slow
		// run on a shared runner is noise (the deploy runner once took 837
		// ms over a 750 ms budget, the package untouched), while an op gone
		// quadratic or unbounded is slow on every run.
		var text string
		var runs []time.Duration
		best := time.Duration(1<<63 - 1)
		for len(runs) < timedRuns && best > budget {
			start := time.Now()
			answer := s.must(s.keeper, s.watch, c.op, c.args).Render()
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
// and after, in total and per bot.
func TestStatsAreIdenticalAcrossTheFold(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a large trail")
	}
	s := bigScene(t)
	queries := []verb.Args{nil, {"bot": "@bot05"}, {"group": "crew"}}
	var before []string
	for _, q := range queries {
		before = append(before, totals(s.w(s.keeper, "stats", q)))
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
		text := s.w(s.keeper, "stats", q)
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
