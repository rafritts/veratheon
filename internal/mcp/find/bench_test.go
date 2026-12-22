package find

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/record"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// TestSearchScale is the search benchmark: a workspace of 20,000 notes and
// a 500,000-row table, generated from a seed, then the index's size, the
// time to build it from nothing, find's latency, and what the index adds
// to a write. It runs only when VERATHEON_SEARCH_BENCH is set, to "1" or
// to "notes,rows"; its numbers are printed with t.Log (go test -v).
// VERATHEON_SEARCH_BENCH_READS=1 measures the reads only.
func TestSearchScale(t *testing.T) {
	spec := os.Getenv("VERATHEON_SEARCH_BENCH")
	if spec == "" {
		t.Skip("set VERATHEON_SEARCH_BENCH=1 (or notes,rows) to run the search benchmark")
	}
	notes, rows := 20000, 500000
	if a, b, ok := strings.Cut(spec, ","); ok {
		notes, _ = strconv.Atoi(a)
		rows, _ = strconv.Atoi(b)
	}
	w := verbtest.New(t)
	bot := w.Redeem("bench-bot", store.KindBot, store.RankChiefOfStaff)
	rng := rand.New(rand.NewSource(7))
	gen := newWords(rng)

	start, first := time.Now(), ""
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		for i := 0; i < notes; i++ {
			topic := gen.topic()
			path := fmt.Sprintf("general/%s/%s-%d", topic, topic, i)
			if i == 0 {
				first = path
			}
			if _, err := store.InsertNote(ctx, conn, path, gen.title(topic, i), gen.body(topic, i), "p_bench-bot", now); err != nil {
				return err
			}
		}
		if _, err := conn.ExecContext(ctx, `CREATE TABLE crm_tickets (id INTEGER PRIMARY KEY, customer INTEGER, topic TEXT, state TEXT, opened TEXT, summary TEXT, contact TEXT)`); err != nil {
			return err
		}
		ins, err := conn.PrepareContext(ctx, `INSERT INTO crm_tickets VALUES (?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer ins.Close()
		states := []string{"open", "waiting", "closed"}
		for i := 1; i <= rows; i++ {
			c := 1 + rng.Intn(20000)
			if _, err := ins.ExecContext(ctx, i, c, gen.topic(), states[rng.Intn(3)], fmt.Sprintf("2026-%02d-%02d", 1+rng.Intn(11), 1+rng.Intn(28)),
				"Customer reports "+gen.topic()+" problem: "+gen.phrase(6), fmt.Sprintf("p%d@example.com", c)); err != nil {
				return err
			}
		}
		return store.RegisterTable(ctx, conn, store.TableRecord{Name: "crm_tickets", Area: "general", Description: "Support tickets.", CreatedBy: "p_bench-bot", CreatedAt: now})
	})
	t.Logf("generated %d notes (items indexed on insert) and %d rows in %s", notes, rows, time.Since(start).Round(time.Millisecond))

	start = time.Now()
	w.Setup(func(ctx context.Context, conn *sql.Conn, _ time.Time) error { return store.RebuildSearch(ctx, conn) })
	t.Logf("back-fill (RebuildSearch: every item and every row, from nothing): %s", time.Since(start).Round(time.Millisecond))
	logSizes(t, w)

	queries := []verb.Args{
		{"q": "refund"}, {"q": "escalation owner"}, {"q": "What is the refund rule for annual plans?"}, {"q": "p4821@example.com"},
		{"q": "4821"}, {"q": "escalaton"}, {"q": "invoic*"}, {"q": `"status current"`}, {"q": "churn", "kind": "row"},
		{"q": "outage", "area": "general"}, {"q": "zebra unicorn"}, {"q": "migration", "in": "title"}, {"q": "renewals", "limit": 50},
		{"q": "pricing problem waiting"}, {"q": "security", "sort": "newest"}, {"q": "deploy", "from": 11},
	}
	measure(t, w, bot, "find", queries, func(a verb.Args) (verb.Verb, string, verb.Args) { return Verb, "search", a })
	measure(t, w, bot, "note op=read (the floor of any call)", []verb.Args{{"path": first}},
		func(a verb.Args) (verb.Verb, string, verb.Args) { return note.Verb, "read", a })

	if os.Getenv("VERATHEON_SEARCH_BENCH_READS") == "" {
		txCost(t, w, gen)
		writeCost(t, w, bot, gen)
	}
}

// txCost is what the index adds inside the write transaction, apart from
// the file's upload: 300 note inserts with the item triggers and without,
// and 300 inserts of 20 rows with and without IndexRowEdits after them.
func txCost(t *testing.T, w *verbtest.World, gen *words) {
	const n = 300
	var notesWith, notesWithout, rowsBase, rowsIndex time.Duration
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		notes := func(round string) (time.Duration, error) {
			t0 := time.Now()
			for i := 0; i < n; i++ {
				if _, err := store.InsertNote(ctx, conn, fmt.Sprintf("general/tx/%s-%d", round, i), "Tx "+round, gen.body("refunds", i), "p_bench-bot", now); err != nil {
					return 0, err
				}
			}
			return time.Since(t0) / n, nil
		}
		var err error
		if notesWith, err = notes("with"); err != nil {
			return err
		}
		for i := 0; i < n; i++ {
			t0 := time.Now()
			var edits []store.RowEdit
			for j := 0; j < 20; j++ {
				vals := []any{nil, int64(i), "refunds", "open", "2026-11-01", "Customer reports " + gen.phrase(5), "x@example.com"}
				res, err := conn.ExecContext(ctx, `INSERT INTO crm_tickets (customer, topic, state, opened, summary, contact) VALUES (?, ?, ?, ?, ?, ?)`, vals[1:]...)
				if err != nil {
					return err
				}
				id, _ := res.LastInsertId()
				vals[0] = id
				edits = append(edits, store.RowEdit{Table: "crm_tickets", NewRowID: id, New: vals})
			}
			t1 := time.Now()
			if err := store.IndexRowEdits(ctx, conn, edits); err != nil {
				return err
			}
			rowsBase += t1.Sub(t0)
			rowsIndex += time.Since(t1)
		}
		// The triggers come back with the savepoint's rollback.
		for _, q := range []string{`SAVEPOINT bench`, `DROP TRIGGER v_notes_search_insert`, `DROP TRIGGER v_notes_search_update`} {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		if notesWithout, err = notes("without"); err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, `ROLLBACK TO bench; RELEASE bench`)
		return err
	})
	pct := func(a, b time.Duration) string { return fmt.Sprintf("%+.0f%%", 100*float64(a)/float64(b)) }
	t.Logf("inside the transaction: a note insert %s with the index, %s without (%s)", notesWith.Round(time.Microsecond), notesWithout.Round(time.Microsecond), pct(notesWith-notesWithout, notesWithout))
	t.Logf("inside the transaction: 20 rows inserted in %s, indexed in %s more (%s)", (rowsBase / n).Round(time.Microsecond), (rowsIndex / n).Round(time.Microsecond), pct(rowsIndex, rowsBase))
}

// measure runs each call once to warm, then 5 more times, and logs p50
// and p95 over every timed call.
func measure(t *testing.T, w *verbtest.World, bot workspace.Credential, what string, calls []verb.Args, as func(verb.Args) (verb.Verb, string, verb.Args)) {
	var all []time.Duration
	slowest, slowestQ := time.Duration(0), ""
	for _, c := range calls {
		v, op, args := as(c)
		w.Do(w.A, bot, v, op, args)
		var each []time.Duration
		for i := 0; i < 5; i++ {
			t0 := time.Now()
			a := w.Do(w.A, bot, v, op, args)
			d := time.Since(t0)
			if a.Code() != obs.OK {
				t.Fatalf("%s %v: %s", what, args, a.Render())
			}
			all = append(all, d)
			each = append(each, d)
			if d > slowest {
				slowest, slowestQ = d, fmt.Sprint(args)
			}
		}
		sort.Slice(each, func(i, j int) bool { return each[i] < each[j] })
		t.Logf("  %s %v: median %s", what, args, each[2].Round(time.Millisecond))
	}
	sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
	t.Logf("%s, warm, %d calls: p50 %s · p95 %s · slowest %s (%s)", what, len(all),
		all[len(all)/2].Round(time.Microsecond*100), all[len(all)*95/100].Round(time.Microsecond*100), slowest.Round(time.Microsecond*100), slowestQ)
}

// writeCost times whole calls, note op=write and record op=sql, with the
// index kept and then out of the way (the item triggers dropped, the
// table marked too big). Each call stores the whole file in the test
// store, so these carry the index's share of the file's size too.
func writeCost(t *testing.T, w *verbtest.World, bot workspace.Credential, gen *words) {
	const n = 60
	signer, err := identity.NewPATSigner([]byte("a bench signing secret of 32+ bytes"))
	if err != nil {
		t.Fatal(err)
	}
	rec := record.New(signer)
	run := func(round string) (time.Duration, time.Duration) {
		var notes, rows time.Duration
		for i := 0; i < n; i++ {
			t0 := time.Now()
			a := w.Do(w.A, bot, note.Verb, "write", verb.Args{"path": fmt.Sprintf("general/bench/%s-%d", round, i), "title": "Bench " + round, "body": gen.body("refunds", i)})
			notes += time.Since(t0)
			verbtest.Want(t, a, obs.OK)
			var vals []string
			for j := 0; j < 20; j++ {
				vals = append(vals, fmt.Sprintf("(%d, 'refunds', 'open', '2026-11-01', 'Customer reports %s', 'x@example.com')", i, gen.phrase(5)))
			}
			t0 = time.Now()
			a = w.Do(w.A, bot, rec, "sql", verb.Args{"request_id": fmt.Sprintf("rq_bench_%s_%d", round, i), "sql": "INSERT INTO crm_tickets (customer, topic, state, opened, summary, contact) VALUES " + strings.Join(vals, ", ")})
			rows += time.Since(t0)
			verbtest.Want(t, a, obs.OK)
		}
		return notes / n, rows / n
	}
	withN, withR := run("with")
	w.Setup(func(ctx context.Context, conn *sql.Conn, _ time.Time) error {
		for _, q := range []string{`DROP TRIGGER v_notes_search_insert`, `DROP TRIGGER v_notes_search_update`,
			`UPDATE v_search_tables SET state = 'too_big' WHERE name = 'crm_tickets'`} {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
	outN, outR := run("without")
	pct := func(a, b time.Duration) string { return fmt.Sprintf("%+.1f%%", 100*(float64(a)-float64(b))/float64(b)) }
	t.Logf("note write, mean of %d: %s with the index, %s without (%s)", n, withN.Round(time.Microsecond*100), outN.Round(time.Microsecond*100), pct(withN, outN))
	t.Logf("record op=sql inserting 20 rows, mean of %d: %s with the index, %s without (%s)", n, withR.Round(time.Microsecond*100), outR.Round(time.Microsecond*100), pct(withR, outR))
}

func logSizes(t *testing.T, w *verbtest.World) {
	out := verbtest.Read(w, func(ctx context.Context, conn *sql.Conn) (string, error) {
		var pages, size int64
		if err := conn.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err != nil {
			return "", err
		}
		if err := conn.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&size); err != nil {
			return "", err
		}
		total := pages * size
		rows, err := conn.QueryContext(ctx, `SELECT name LIKE 'v_search%' AND name NOT LIKE 'v_search_entries%', sum(pgsize) FROM dbstat GROUP BY 1`)
		if err != nil {
			return fmt.Sprintf("file %d MB (dbstat is not compiled in: no split)", total>>20), nil
		}
		defer rows.Close()
		var index int64
		for rows.Next() {
			var isIndex bool
			var n int64
			if err := rows.Scan(&isIndex, &n); err != nil {
				return "", err
			}
			if isIndex {
				index += n
			}
		}
		return fmt.Sprintf("file %.1f MB, of which the full-text index is %.1f MB (%.0f%%)", float64(total)/(1<<20), float64(index)/(1<<20), 100*float64(index)/float64(total)), rows.Err()
	})
	t.Log("size: " + out)
}

// words makes text that reads like a team's notes: a Zipf spread over a
// few thousand words, with topic words, owners and statuses.
type words struct {
	rng    *rand.Rand
	vocab  []string
	zipf   *rand.Zipf
	topics []string
}

func newWords(rng *rand.Rand) *words {
	base := strings.Fields(`customer account refund invoice escalate owner ticket notify check record plan renewal
		outage deploy migration pricing churn security onboarding contract billing rollback incident release support
		team review draft current stale weekly monthly quarter report export import access audit backup restore
		alert pager latency error retry queue worker cache region database schema index replica failover`)
	vocab := append([]string(nil), base...)
	syll := []string{"ka", "lo", "mi", "ne", "ru", "sa", "ti", "vo", "ze", "pa", "dro", "fen", "gal", "hux", "jor"}
	for len(vocab) < 6000 {
		vocab = append(vocab, syll[rng.Intn(len(syll))]+syll[rng.Intn(len(syll))]+syll[rng.Intn(len(syll))])
	}
	return &words{rng: rng, vocab: vocab, zipf: rand.NewZipf(rng, 1.1, 2, uint64(len(vocab)-1)),
		topics: strings.Fields("churn deploy escalation invoices migration onboarding outage pricing refunds renewals security sla")}
}

func (g *words) topic() string { return g.topics[g.rng.Intn(len(g.topics))] }

func (g *words) phrase(n int) string {
	out := make([]string, n)
	for i := range out {
		out[i] = g.vocab[g.zipf.Uint64()]
	}
	return strings.Join(out, " ")
}

func (g *words) title(topic string, i int) string { return fmt.Sprintf("%s procedure %d", topic, i) }

func (g *words) body(topic string, i int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s %d\n", topic, i)
	for p := 0; p < 4+g.rng.Intn(8); p++ {
		b.WriteString(g.phrase(12+g.rng.Intn(20)) + ".\n")
	}
	owners := []string{"atlas", "mira", "juno", "pax"}
	status := []string{"current", "draft", "stale?"}
	fmt.Fprintf(&b, "Owner: %s. Status: %s. Customer: #crm_tickets/%d\n", owners[g.rng.Intn(4)], status[g.rng.Intn(3)], 1+g.rng.Intn(500000))
	return b.String()
}
