package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// The door runs work with a wait again while it answers Again, each run a
// separate call to the service with nothing held between, waking at the
// moment the answer names; it never really sleeps here.
func TestTheDoorRunsAWaitingCallAgain(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	frees := now.Add(500 * time.Millisecond) // a lease ending
	runs := 0
	v := verb.Verb{Name: "w", Summary: "test", Ops: []verb.Op{{Name: "take", Mutates: true,
		Build: func(verb.Args) (verb.Work, error) {
			return verb.Work{Wait: 10 * time.Second, Run: func(_ context.Context, tx *workspace.Tx) (answer.Answer, error) {
				runs++
				if runs < 3 {
					return answer.Answer{Body: "nothing", Again: &answer.Again{At: frees}}, nil
				}
				return answer.Answer{Body: "taken"}, nil
			}}, nil
		}}}}
	var slept []time.Duration
	d := &fakeDo{caller: workspace.Caller{ID: "p", Rank: store.RankWorking}}
	s := New(Config{Verbs: []verb.Verb{v}, Service: d, Signer: signer, Redeemer: &fakeRedeem{},
		Now: func() time.Time { return now },
		Sleep: func(_ context.Context, dd time.Duration) bool {
			slept = append(slept, dd)
			now = now.Add(dd)
			return true
		}})
	token, _, _ := signer.Issue(wsID)
	a, _ := s.serve(context.Background(), s.verbs["w"], map[string]any{"op": "take", "pat": token}, http.Header{}, "r1")
	if a.Body != "taken" || len(d.reqs) != 3 {
		t.Fatalf("want three runs ending in the take, got %d: %s", len(d.reqs), a.Render())
	}
	if len(slept) != 2 || slept[0] != 750*time.Millisecond || slept[1] != verb.PollEvery {
		t.Errorf("want a wake just after the named moment, then a poll; got %v", slept)
	}
	for k, r := range d.reqs {
		if r.Wait.For != 10*time.Second || !r.Wait.More || r.RequestID != "r1" {
			t.Errorf("run %d: %+v", k, r)
		}
	}

	d.reqs, runs, slept = nil, 0, nil
	if a, _ := s.serve(context.Background(), s.verbs["w"], map[string]any{"op": "take", "pat": token, "dry_run": true}, http.Header{}, ""); len(d.reqs) != 1 || len(slept) != 0 {
		t.Fatalf("a dry run answers at once: %d runs, %s", len(d.reqs), a.Render())
	}
}
