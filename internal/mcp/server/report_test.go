package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// reportingDo keeps the Doer's contract: a failure it answers with has been
// reported already.
type reportingDo struct{}

func (reportingDo) Do(ctx context.Context, req workspace.Request, _ workspace.Op) answer.Answer {
	err := obs.E(obs.Internal, "apply", errors.New("boom"))
	obs.Fail(ctx, req.Verb+" "+req.Op, err)
	return answer.Answer{Refusal: answer.Refuse(err)}
}

func countEvents(t *testing.T, buf *bytes.Buffer) map[string]int {
	t.Helper()
	n := map[string]int{}
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
		n[m["event"].(string)]++
	}
	return n
}

// One failure is one error line: the Doer's, not a second from the door. A
// refusal has none.
func TestOneErrorLinePerFailure(t *testing.T) {
	token, _, _ := signer.Issue(wsID)
	for _, c := range []struct {
		name string
		do   Doer
		args string
		want map[string]int
	}{
		{"failure inside the Doer", reportingDo{}, `{"op":"read","pat":"` + token + `"}`, map[string]int{"call": 1, "error": 1}},
		{"refusal at the door", reportingDo{}, `{"op":"read"}`, map[string]int{"call": 1}},
		{"answered", &fakeDo{}, `{"op":"read","pat":"` + token + `"}`, map[string]int{"call": 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			closeLog, _ := obs.Init(obs.Config{Service: "test", Out: &buf})
			defer closeLog()
			s := New(Config{Verbs: []verb.Verb{testVerb()}, Service: c.do, Signer: signer, Redeemer: &fakeRedeem{}})
			_, err := s.tool(testVerb())(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage(c.args)}})
			if err != nil {
				t.Fatal(err)
			}
			got := countEvents(t, &buf)
			if len(got) != len(c.want) || got["call"] != c.want["call"] || got["error"] != c.want["error"] {
				t.Fatalf("want %v, got %v:\n%s", c.want, got, buf.String())
			}
		})
	}
}
