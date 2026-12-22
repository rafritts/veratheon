package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

// errorLines counts the "error" lines in what obs wrote.
func errorLines(t *testing.T, buf *bytes.Buffer) int {
	t.Helper()
	n := 0
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
		if m["event"] == "error" {
			n++
		}
	}
	return n
}

// Do reports a failure once, with its cause; the door then ends the call
// with EndWith, so each failure has exactly one error line. A refusal has
// none.
func TestDoReportsEachFailureOnce(t *testing.T) {
	boom := func(context.Context, *Tx) (answer.Answer, error) {
		return answer.Answer{}, obs.E(obs.Internal, "apply", errors.New("boom"))
	}
	panics := func(context.Context, *Tx) (answer.Answer, error) { panic("defect") }
	human := Credential{HumanID: "h1"}
	cases := []struct {
		name  string
		op    Op
		cred  Credential
		code  obs.Code
		lines int
	}{
		{"read fails", Op{Run: boom}, human, obs.Internal, 1},
		{"write fails", Op{Mutates: true, Run: boom}, human, obs.Internal, 1},
		{"op panics", Op{Mutates: true, Run: panics}, human, obs.Internal, 1},
		{"refusal", readNote("a/b"), Credential{}, obs.NoCredential, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := memstore.New()
			m := newMachine(t, st, Config{})
			m.svc.Do(context.Background(), req(human, "t", "seed", ""), writeNote("seed/x", "x", nil))

			var buf bytes.Buffer
			closeLog, _ := obs.Init(obs.Config{Service: "test", Out: &buf})
			defer closeLog()
			ctx, call := obs.Begin(context.Background(), "mcp", "")
			a := m.svc.Do(ctx, req(c.cred, "t", "x", ""), c.op)
			call.EndWith(ctx, a.Code())
			if a.Code() != c.code {
				t.Fatalf("want %s, got %s", c.code, a.Code())
			}
			if got := errorLines(t, &buf); got != c.lines {
				t.Fatalf("want %d error lines, got %d:\n%s", c.lines, got, buf.String())
			}
		})
	}
}

// A store failure that keeps the file from being had is reported by Do too.
func TestDoReportsAStoreFailureOnce(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	st.Fail(memstore.OpGet, 1, obs.StoreUnreachable)
	var buf bytes.Buffer
	closeLog, _ := obs.Init(obs.Config{Service: "test", Out: &buf})
	defer closeLog()
	ctx, call := obs.Begin(context.Background(), "mcp", "")
	a := m.svc.Do(ctx, req(Credential{HumanID: "h1"}, "t", "x", ""), readNote("a/b"))
	call.EndWith(ctx, a.Code())
	if a.Code() != obs.StoreUnreachable {
		t.Fatalf("want store_unreachable, got:\n%s", a.Render())
	}
	if got := errorLines(t, &buf); got != 1 {
		t.Fatalf("want 1 error line, got %d:\n%s", got, buf.String())
	}
}
