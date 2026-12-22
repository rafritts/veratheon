package server

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

const otherWS = "00000000-0000-4000-8000-000000000099"

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func capServer(d *fakeDo, c *clock, cfg Config) *Server {
	cfg.Verbs, cfg.Service, cfg.Signer, cfg.Redeemer, cfg.Now = []verb.Verb{testVerb()}, d, signer, &fakeRedeem{}, c.Now
	return New(cfg)
}

func call(s *Server, header http.Header, pat string) answer.Answer {
	if header == nil {
		header = http.Header{}
	}
	a, _ := s.serve(context.Background(), s.verbs["t"], map[string]any{"op": "read", "pat": pat}, header, "")
	return a
}

// The call past a bot's cap in a minute is refused with the seconds left,
// without reaching the workspace: no file is opened and nothing is
// written to its log. Another bot of the same workspace is not held back,
// and the next minute lets the first through again.
func TestOneBotIsCappedPerMinute(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	d := &fakeDo{caller: workspace.Caller{ID: "p", Rank: store.RankWorking}}
	s := capServer(d, c, Config{})
	bot, _, _ := signer.Issue(wsID)
	other, _, _ := signer.Issue(wsID)
	for i := 0; i < limits.BotCallsPerMinute; i++ {
		if a := call(s, nil, bot); a.Refused() {
			t.Fatalf("call %d refused: %s", i+1, a.Render())
		}
	}
	c.now = c.now.Add(17 * time.Second)
	a := call(s, nil, bot)
	if a.Code() != obs.RateLimited {
		t.Fatalf("call %d: %s", limits.BotCallsPerMinute+1, a.Render())
	}
	text := a.Render()
	for _, want := range []string{"120 calls a minute", "nothing was done", "wait 43 seconds", "send the same call again"} {
		if !strings.Contains(text, want) {
			t.Errorf("refusal lacks %q:\n%s", want, text)
		}
	}
	if len(d.reqs) != limits.BotCallsPerMinute {
		t.Fatalf("the refused call reached the workspace: %d runs", len(d.reqs))
	}
	if a := call(s, nil, other); a.Refused() {
		t.Fatalf("another bot of the workspace held back: %s", a.Render())
	}
	c.now = c.now.Add(43 * time.Second)
	if a := call(s, nil, bot); a.Refused() {
		t.Fatalf("a new minute still refused: %s", a.Render())
	}
}

// Many bots of one workspace together meet the workspace's cap; a bot of
// another workspace does not.
func TestTheWorkspaceCapHoldsAcrossBots(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	d := &fakeDo{caller: workspace.Caller{ID: "p", Rank: store.RankWorking}}
	s := capServer(d, c, Config{WorkspaceCallLimit: 5})
	for i := 0; i < 5; i++ {
		bot, _, _ := signer.Issue(wsID)
		if a := call(s, nil, bot); a.Refused() {
			t.Fatalf("bot %d refused: %s", i+1, a.Render())
		}
	}
	fresh, _, _ := signer.Issue(wsID)
	a := call(s, nil, fresh)
	if a.Code() != obs.RateLimited || !strings.Contains(a.Render(), "5 calls a minute from all of this workspace's bots") {
		t.Fatalf("sixth call of the workspace: %s", a.Render())
	}
	if len(d.reqs) != 5 {
		t.Fatalf("the refused call reached the workspace: %d runs", len(d.reqs))
	}
	elsewhere, _, _ := signer.Issue(otherWS)
	if a := call(s, nil, elsewhere); a.Refused() {
		t.Fatalf("another workspace held back: %s", a.Render())
	}
}

// A take that waits is run several times at the door and counted once.
func TestAWaitingTakeCountsOnce(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	runs := 0
	v := verb.Verb{Name: "w", Summary: "test", Ops: []verb.Op{{Name: "take", Mutates: true,
		Build: func(verb.Args) (verb.Work, error) {
			return verb.Work{Wait: 10 * time.Second, Run: func(context.Context, *workspace.Tx) (answer.Answer, error) {
				runs++
				if runs < 4 {
					return answer.Answer{Body: "nothing", Again: &answer.Again{At: c.now.Add(time.Second)}}, nil
				}
				return answer.Answer{Body: "taken"}, nil
			}}, nil
		}}}}
	d := &fakeDo{caller: workspace.Caller{ID: "p", Rank: store.RankWorking}}
	s := New(Config{Verbs: []verb.Verb{v}, Service: d, Signer: signer, Redeemer: &fakeRedeem{}, BotCallLimit: 2, Now: c.Now,
		Sleep: func(_ context.Context, dd time.Duration) bool { c.now = c.now.Add(dd); return true }})
	bot, _, _ := signer.Issue(wsID)
	take := func() answer.Answer {
		a, _ := s.serve(context.Background(), s.verbs["w"], map[string]any{"op": "take", "pat": bot}, http.Header{}, "")
		return a
	}
	if a := take(); a.Body != "taken" || runs != 4 {
		t.Fatalf("the waiting take: %d runs, %s", runs, a.Render())
	}
	if a := take(); a.Refused() {
		t.Fatalf("second call refused, so the wait counted more than once: %s", a.Render())
	}
	if a := take(); a.Code() != obs.RateLimited {
		t.Fatalf("third call: %s", a.Render())
	}
}

// Past the cap on failed credentials from one address, a call with a bad
// or missing PAT is answered rate_limited; a valid PAT from the same
// address still works, and another address is not held back. A PAT the
// workspace refuses counts too.
func TestFailedCredentialsAreCappedPerAddress(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	d := &fakeDo{caller: workspace.Caller{ID: "p", Rank: store.RankWorking}}
	s := capServer(d, c, Config{FailedCredentialLimit: 3})
	from := func(addr string) http.Header {
		h := http.Header{}
		h.Set(addrHeader, addr)
		return h
	}
	if a := call(s, from("203.0.113.5"), "vth_pat_forged"); a.Code() != obs.BadCredential {
		t.Fatalf("first bad PAT: %s", a.Render())
	}
	if a := call(s, from("203.0.113.5"), ""); a.Code() != obs.NoCredential {
		t.Fatalf("missing PAT: %s", a.Render())
	}
	evicted, _, _ := signer.Issue(wsID)
	d.refuse = obs.E(obs.Evicted, "PAT holder evicted", nil)
	if a := call(s, from("203.0.113.5"), evicted); a.Code() != obs.Evicted {
		t.Fatalf("evicted PAT: %s", a.Render())
	}
	// Replaying the evicted PAT meets the address's failed-credential cap
	// without touching the workspace or spending the workspace's call cap.
	callsBefore := len(d.reqs)
	if a := call(s, from("203.0.113.5"), evicted); a.Code() != obs.RateLimited || len(d.reqs) != callsBefore {
		t.Fatalf("replayed evicted PAT: calls=%d->%d %s", callsBefore, len(d.reqs), a.Render())
	}
	d.refuse = nil
	a := call(s, from("203.0.113.5"), "vth_pat_forged")
	if a.Code() != obs.RateLimited || !strings.Contains(a.Render(), "3 calls a minute without a valid PAT") || !strings.Contains(a.Render(), "wait 60 seconds") {
		t.Fatalf("fourth failure: %s", a.Render())
	}
	good, _, _ := signer.Issue(wsID)
	if a := call(s, from("203.0.113.5"), good); a.Refused() {
		t.Fatalf("a valid PAT from the address held back: %s", a.Render())
	}
	if a := call(s, from("198.51.100.7"), "vth_pat_forged"); a.Code() != obs.BadCredential {
		t.Fatalf("another address: %s", a.Render())
	}
}

// The call line of a refused call names the cap and the bot by the start
// of its PAT's hash, never the PAT.
func TestARefusedCallIsLoggedWithTheBotAndTheCap(t *testing.T) {
	var buf bytes.Buffer
	closeLog, _ := obs.Init(obs.Config{Service: "test", Out: &buf})
	defer closeLog()
	c := &clock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	s := capServer(&fakeDo{caller: workspace.Caller{ID: "p", Rank: store.RankWorking}}, c, Config{BotCallLimit: 1})
	bot, hash, _ := signer.Issue(wsID)
	call(s, nil, bot)
	ctx, oc := obs.Begin(context.Background(), "mcp", "")
	_, cause := s.serve(ctx, s.verbs["t"], map[string]any{"op": "read", "pat": bot}, http.Header{}, "")
	oc.End(ctx, cause)
	line := buf.String()
	for _, want := range []string{`"code":"rate_limited"`, `"limited":"bot"`, `"cap":1`, `"credential":"` + hash[:12] + `"`, `"workspace":"` + wsID + `"`} {
		if !strings.Contains(line, want) {
			t.Errorf("call line lacks %s:\n%s", want, line)
		}
	}
	if strings.Contains(line, bot) || strings.Contains(line, hash) {
		t.Fatalf("the PAT or its whole hash was logged:\n%s", line)
	}
	if identity.HashPAT(bot) != hash {
		t.Fatal("hash is not the PAT's")
	}
}
