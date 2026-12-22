package server

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

const wsID = "6f1c2b9e-1d2a-4b3c-8d4e-5f6a7b8c9d0e"

func TestClosest(t *testing.T) {
	ops := []string{"write", "edit", "read", "status", "history", "briefing"}
	cases := []struct {
		in   string
		want string
	}{
		{"breifing", "briefing"},
		{"raed", "read"},
		{"wirte", "write"},
		{"hist", "history"},
		{"zzzzzz", ""},
	}
	for _, c := range cases {
		got := strings.Join(closest(c.in, ops), ",")
		if !strings.HasPrefix(got, c.want) || (c.want == "" && got != "") {
			t.Errorf("closest(%q) = %q, want %q first", c.in, got, c.want)
		}
	}
}

func TestScrub(t *testing.T) {
	if got := scrub("op vth_pat_abc_def_ghi tail"); strings.Contains(got, "abc") {
		t.Fatalf("scrub left the PAT: %q", got)
	}
	if scrub("briefing") != "briefing" {
		t.Fatal("scrub changed a plain name")
	}
}

// fakeDo records what reached the workspace service.
type fakeDo struct {
	reqs   []workspace.Request
	caller workspace.Caller
	refuse error // when set, every call is refused with it, as the workspace would
}

func (f *fakeDo) Do(ctx context.Context, req workspace.Request, op workspace.Op) answer.Answer {
	f.reqs = append(f.reqs, req)
	if f.refuse != nil {
		return answer.Answer{Refusal: answer.Refuse(f.refuse)}
	}
	a, err := op.Run(ctx, &workspace.Tx{Caller: f.caller})
	if err != nil {
		return answer.Answer{Refusal: answer.Refuse(err)}
	}
	return a
}

type fakeRedeem struct{ calls, consumed int }

func (f *fakeRedeem) PeekCode(context.Context, string) (string, error) {
	f.calls++
	return wsID, nil
}

func (f *fakeRedeem) ConsumeCode(context.Context, string) error {
	f.consumed++
	return nil
}

var signer, _ = identity.NewPATSigner([]byte("a test signing secret of 32+ bytes"))

func testVerb() verb.Verb {
	ok := func(verb.Args) (verb.Work, error) {
		return verb.Work{Run: func(context.Context, *workspace.Tx) (answer.Answer, error) {
			return answer.Answer{Body: "done"}, nil
		}}, nil
	}
	return verb.Verb{Name: "t", Summary: "test", Ops: []verb.Op{
		{Name: "read", Build: ok},
		{Name: "admin", Rank: "librarian", Build: ok},
		{Name: "search", Args: []verb.Arg{{Name: "text", Type: verb.String}}, Aliases: map[string]string{"q": "text"},
			Build: func(a verb.Args) (verb.Work, error) {
				if _, err := a.Need("text"); err != nil {
					return verb.Work{}, err
				}
				return ok(a)
			}},
		{Name: "request", Redeems: true, Mutates: true, Args: []verb.Arg{{Name: "code", Type: verb.String, Required: true}}, Build: ok},
	}}
}

func newTestServer(d *fakeDo, r *fakeRedeem) *Server {
	return New(Config{Verbs: []verb.Verb{testVerb()}, Service: d, Signer: signer, Redeemer: r, RedeemLimit: 2})
}

func TestServe(t *testing.T) {
	token, _, _ := signer.Issue(wsID)
	cases := []struct {
		name   string
		args   map[string]any
		header string
		caller store.Rank
		want   obs.Code
		reach  bool // reaches the workspace service
	}{
		{"no PAT", map[string]any{"op": "read"}, "", "", obs.NoCredential, false},
		{"forged PAT", map[string]any{"op": "read", "pat": "vth_pat_x_y_z"}, "", "", obs.BadCredential, false},
		{"PAT in header", map[string]any{"op": "read"}, "Bearer " + token, store.RankWorking, obs.OK, true},
		{"PAT argument", map[string]any{"op": "read", "pat": token}, "", store.RankWorking, obs.OK, true},
		{"unknown op", map[string]any{"op": "raed", "pat": token}, "", "", obs.BadRequest, false},
		{"unknown argument", map[string]any{"op": "read", "pat": token, "colour": 1}, "", "", obs.BadRequest, false},
		{"alias taken as its argument", map[string]any{"op": "search", "pat": token, "q": "x"}, "", store.RankWorking, obs.OK, true},
		{"alias beside its argument", map[string]any{"op": "search", "pat": token, "q": "x", "text": "y"}, "", "", obs.BadRequest, false},
		{"bad universal", map[string]any{"op": "read", "pat": token, "dry_run": "maybe"}, "", "", obs.BadRequest, false},
		{"rank too low", map[string]any{"op": "admin", "pat": token}, "", store.RankWorking, obs.RankRequired, true},
		{"rank enough", map[string]any{"op": "admin", "pat": token}, "", store.RankChiefOfStaff, obs.OK, true},
		{"help needs nothing", map[string]any{"op": "help"}, "", "", obs.OK, false},
		{"redeem dry run", map[string]any{"op": "request", "code": "A2B3-C4D5", "dry_run": true}, "", "", obs.BadRequest, false},
		{"redeem bad code shape", map[string]any{"op": "request", "code": "nope"}, "", "", obs.BadCredential, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := &fakeDo{caller: workspace.Caller{ID: "p", Rank: c.caller}}
			s := newTestServer(d, &fakeRedeem{})
			h := http.Header{}
			if c.header != "" {
				h.Set("Authorization", c.header)
			}
			a, _ := s.serve(context.Background(), s.verbs["t"], c.args, h, "")
			if a.Code() != c.want {
				t.Fatalf("code %s, want %s:\n%s", a.Code(), c.want, a.Render())
			}
			if (len(d.reqs) > 0) != c.reach {
				t.Fatalf("reached service = %v", len(d.reqs) > 0)
			}
			if strings.Contains(a.Render(), token) {
				t.Fatal("a PAT was echoed")
			}
		})
	}
}

func TestRedeemIsRateLimited(t *testing.T) {
	d, r := &fakeDo{}, &fakeRedeem{}
	s := newTestServer(d, r)
	h := http.Header{}
	h.Set(addrHeader, "203.0.113.9")
	args := map[string]any{"op": "request", "code": "A2B3-C4D5"}
	for i := 0; i < 2; i++ {
		if a, _ := s.serve(context.Background(), s.verbs["t"], args, h, ""); a.Refused() {
			t.Fatalf("attempt %d refused: %s", i, a.Render())
		}
	}
	a, _ := s.serve(context.Background(), s.verbs["t"], args, h, "")
	if a.Code() != obs.RateLimited || r.calls != 2 {
		t.Fatalf("third attempt: %s, supabase asked %d times", a.Code(), r.calls)
	}
	if !d.reqs[0].Credential.Redeeming || d.reqs[0].WorkspaceID != wsID {
		t.Fatalf("redeemed request = %+v", d.reqs[0])
	}
}

// A redemption the workspace refuses (at its cap on bots, say) leaves the
// code unspent; one it accepts spends it.
func TestRedeemSpendsTheCodeOnlyWhenAccepted(t *testing.T) {
	d, r := &fakeDo{refuse: obs.E(obs.PlanCap, "plan cap on bots reached", nil)}, &fakeRedeem{}
	s := newTestServer(d, r)
	args := map[string]any{"op": "request", "code": "A2B3-C4D5"}
	if a, _ := s.serve(context.Background(), s.verbs["t"], args, http.Header{}, ""); a.Code() != obs.PlanCap || r.consumed != 0 {
		t.Fatalf("refused at the cap: %s, consumed %d", a.Code(), r.consumed)
	}
	d.refuse = nil
	if a, _ := s.serve(context.Background(), s.verbs["t"], args, http.Header{}, ""); a.Refused() || r.consumed != 1 {
		t.Fatalf("accepted: %s, consumed %d", a.Render(), r.consumed)
	}
}

func TestNoPATInLogs(t *testing.T) {
	var buf bytes.Buffer
	closeLog, _ := obs.Init(obs.Config{Service: "test", Out: &buf, Dev: true})
	defer closeLog()
	token, _, _ := signer.Issue(wsID)
	s := newTestServer(&fakeDo{caller: workspace.Caller{ID: "p", Rank: store.RankWorking}}, &fakeRedeem{})
	for _, args := range []map[string]any{
		{"op": "read", "pat": token},
		{"op": token, "pat": token},
		{"op": "read", "pat": token, token: "x"},
	} {
		ctx, call := obs.Begin(context.Background(), "mcp", "")
		a, cause := s.serve(ctx, s.verbs["t"], args, http.Header{}, "")
		if strings.Contains(a.Render(), token) {
			t.Fatalf("answer echoes the PAT:\n%s", a.Render())
		}
		call.End(ctx, cause)
	}
	if strings.Contains(buf.String(), token) {
		t.Fatalf("PAT in logs:\n%s", buf.String())
	}
}

func TestDrainingAnswersRetryShortly(t *testing.T) {
	s := New(Config{Verbs: []verb.Verb{testVerb()}, Service: &fakeDo{}, Signer: signer, Redeemer: &fakeRedeem{},
		Draining: func() bool { return true }})
	a, _ := s.serve(context.Background(), s.verbs["t"], map[string]any{"op": "read"}, http.Header{}, "")
	if a.Code() != obs.ShuttingDown || !strings.Contains(a.Render(), "send the same call again") {
		t.Fatalf("while draining:\n%s", a.Render())
	}
}
