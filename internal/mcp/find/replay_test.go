package find

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// TestSearchReplay replays find calls against a real workspace file, as
// one of its principals, and writes each answer, its bytes and its time:
// how a change to find is measured against the search benchmark's own
// workspace before and after. It runs only when VERATHEON_SEARCH_REPLAY
// names a copy of a workspace file (it is upgraded in the test store, never
// in place). VERATHEON_SEARCH_REPLAY_AS names the principal (scout by
// default), VERATHEON_SEARCH_REPLAY_CALLS a JSON-lines file of calls
// ({"task", "verb": "find", "args"}; other verbs are skipped), and
// VERATHEON_SEARCH_REPLAY_OUT where the answers go.
func TestSearchReplay(t *testing.T) {
	path := os.Getenv("VERATHEON_SEARCH_REPLAY")
	if path == "" {
		t.Skip("set VERATHEON_SEARCH_REPLAY to a copy of a workspace file to replay find against it")
	}
	as := os.Getenv("VERATHEON_SEARCH_REPLAY_AS")
	if as == "" {
		as = "scout"
	}
	w := verbtest.New(t)
	w.Adopt(path)
	start := time.Now()
	id := verbtest.Read(w, func(ctx context.Context, conn *sql.Conn) (string, error) {
		p, err := store.PrincipalByName(ctx, conn, as)
		return p.ID, err
	})
	t.Logf("opened (and upgraded, if behind) in %s", time.Since(start).Round(time.Millisecond))
	cred := w.Issue(id)

	type call struct {
		Task string    `json:"task"`
		Verb string    `json:"verb"`
		Args verb.Args `json:"args"`
	}
	var calls []call
	f, err := os.Open(os.Getenv("VERATHEON_SEARCH_REPLAY_CALLS"))
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var c call
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		if c.Verb == "find" && c.Args["op"] == nil {
			calls = append(calls, c)
		}
	}
	f.Close()
	out, err := os.Create(os.Getenv("VERATHEON_SEARCH_REPLAY_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	enc := json.NewEncoder(out)
	var times []time.Duration
	total := 0
	for _, c := range calls {
		w.Do(w.A, cred, Verb, "search", c.Args) // warm
		t0 := time.Now()
		a := w.Do(w.A, cred, Verb, "search", c.Args)
		d := time.Since(t0)
		body := a.Render()
		times = append(times, d)
		total += len(body)
		if err := enc.Encode(map[string]any{"task": c.Task, "args": c.Args, "bytes": len(body), "ms": d.Milliseconds(), "body": body}); err != nil {
			t.Fatal(err)
		}
	}
	if len(times) == 0 {
		return
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	t.Logf("%d calls · %d bytes per answer · p50 %s · p95 %s", len(calls), total/len(calls),
		times[len(times)/2].Round(time.Millisecond), times[len(times)*95/100].Round(time.Millisecond))
}
