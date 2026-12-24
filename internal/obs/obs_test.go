package obs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func lines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if l == "" {
			continue
		}
		m := map[string]any{}
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
		out = append(out, m)
	}
	return out
}

func TestCodeOf(t *testing.T) {
	if CodeOf(nil) != OK {
		t.Fatal("nil must be OK")
	}
	if CodeOf(errors.New("plain")) != Internal {
		t.Fatal("an uncoded error must be Internal")
	}
	inner := E(PushRefused, "push", nil)
	outer := E(WorkspaceBusy, "gave up", inner)
	if CodeOf(outer) != WorkspaceBusy {
		t.Fatal("outermost code wins")
	}
	if !Is(outer, PushRefused) {
		t.Fatal("Is must see through the chain")
	}
	if !strings.Contains(StackOf(outer), "TestCodeOf") {
		t.Fatalf("stack should name where the error was made, got %q", StackOf(outer))
	}
}

func TestCallWritesOneLineForARefusal(t *testing.T) {
	var buf bytes.Buffer
	if _, err := Init(Config{Service: "app", Version: "test", Out: &buf}); err != nil {
		t.Fatal(err)
	}
	ctx, c := Begin(context.Background(), "mcp", "")
	c.Workspace, c.Verb, c.Op = "ws1", "note", "read"
	c.End(ctx, E(NoWriteGrant, "write refused", nil))

	got := lines(t, &buf)
	if len(got) != 1 {
		t.Fatalf("a refusal is one call line and no error line, got %d", len(got))
	}
	l := got[0]
	if l["event"] != "call" || l["outcome"] != "refused" || l["code"] != "no_write_grant" {
		t.Fatalf("unexpected line: %v", l)
	}
	if l["request_id"] == "" || l["service"] != "app" {
		t.Fatalf("missing identifying fields: %v", l)
	}
}

func TestCallWritesAnErrorLineForAFailure(t *testing.T) {
	var buf bytes.Buffer
	_, _ = Init(Config{Service: "app", Version: "test", Out: &buf})
	ctx, c := Begin(context.Background(), "mcp", "req_x")
	c.AddStorage(Storage{PushRefusals: 2})
	c.End(ctx, E(Internal, "apply", errors.New("boom")))

	got := lines(t, &buf)
	if len(got) != 2 || got[1]["event"] != "error" {
		t.Fatalf("want call + error, got %v", got)
	}
	if got[0]["push_refusals"].(float64) != 2 || got[1]["request_id"] != "req_x" {
		t.Fatalf("unexpected lines: %v", got)
	}
	if got[1]["stack"] == "" {
		t.Fatal("an error line carries a stack")
	}
}

func TestEndWithWritesTheCallLineOnly(t *testing.T) {
	var buf bytes.Buffer
	_, _ = Init(Config{Service: "app", Version: "test", Out: &buf})
	ctx, c := Begin(context.Background(), "mcp", "req_y")
	c.Verb, c.Op = "note", "write"
	Fail(ctx, "note write", E(Internal, "apply", errors.New("boom")))
	c.EndWith(ctx, Internal)

	got := lines(t, &buf)
	if len(got) != 2 || got[0]["event"] != "error" || got[1]["event"] != "call" {
		t.Fatalf("want the one error line already reported and the call line, got %v", got)
	}
	if got[1]["code"] != "internal" || got[1]["outcome"] != "failed" || got[1]["request_id"] != "req_y" {
		t.Fatalf("unexpected call line: %v", got[1])
	}
}

func TestContentIsDroppedOutsideDev(t *testing.T) {
	const marker = "SECRET-MARKER-7731"
	for _, devOn := range []bool{false, true} {
		var buf bytes.Buffer
		_, _ = Init(Config{Service: "app", Version: "test", Out: &buf, Dev: devOn})
		ctx, c := Begin(context.Background(), "mcp", "")
		c.Set(Content("sql", marker))
		c.End(ctx, nil)
		if strings.Contains(buf.String(), marker) != devOn {
			t.Fatalf("dev=%v: content presence wrong: %s", devOn, buf.String())
		}
	}
}
