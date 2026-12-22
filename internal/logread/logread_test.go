package logread

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

var now = time.Date(2026, 11, 26, 10, 30, 0, 0, time.UTC)

func fixture(name string) string { return filepath.Join("testdata", name) }

func opts(files ...string) (*Options, *bytes.Buffer, *bytes.Buffer) {
	var out, errOut bytes.Buffer
	return &Options{
		Files: files, Out: &out, ErrOut: &errOut, Since: "all", Over: 2 * time.Second, N: 50,
		Root: "/src/veratheon-tyrant", Module: "github.com/rafritts/veratheon-tyrant",
		PollEvery: 10 * time.Millisecond, Now: func() time.Time { return now },
	}, &out, &errOut
}

func both() []string { return []string{fixture("app.jsonl"), fixture("web.jsonl")} }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func contains(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("output lacks %q:\n%s", w, got)
		}
	}
}

func lacks(t *testing.T, got string, bad ...string) {
	t.Helper()
	for _, b := range bad {
		if strings.Contains(got, b) {
			t.Errorf("output should not contain %q:\n%s", b, got)
		}
	}
}

func lastLine(s string) string {
	ls := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return ls[len(ls)-1]
}

func TestErrors(t *testing.T) {
	cases := []struct {
		name, since string
		full        bool
		want, not   []string
	}{
		{"all", "all", false, []string{
			"FAILED CALL", "what=\"note write\"", "<- disk I/O error",
			"internal/checkout.(*Manager).apply internal/checkout/manager.go:120",
			"(2 frames outside this module; --full shows them)",
			"at postNote (src/app/api/notes/route.ts:42:11)",
			"4 errors (3 error lines, 1 failed call) in the logs across app, web, web-client; 1 distinct code: internal",
			"skipped 2 non-JSON lines",
		}, []string{"net/http", "node_modules", "req_c", "startup"}},
		{"full stack", "all", true, []string{"net/http.HandlerFunc.ServeHTTP", "node_modules/next"}, nil},
		{"window", "5m", false, []string{"req_e", "1 error (1 error line, 0 failed calls) in the last 5m across web-client"}, []string{"req_b"}},
		{"nothing", "1m", false, []string{"no errors in the last 1m"}, []string{"ERROR"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o, out, _ := opts(both()...)
			o.Since, o.Full = c.since, c.full
			must(t, o.Errors(context.Background()))
			contains(t, out.String(), c.want...)
			lacks(t, out.String(), c.not...)
		})
	}
}

func TestErrorsOldestFirst(t *testing.T) {
	o, out, _ := opts(both()...)
	must(t, o.Errors(context.Background()))
	s := out.String()
	if !(strings.Index(s, "req_b") < strings.Index(s, "api notes") && strings.Index(s, "api notes") < strings.Index(s, "req_e")) {
		t.Fatalf("not in time order:\n%s", s)
	}
}

func TestMissingFilesAreNamed(t *testing.T) {
	o, out, _ := opts(filepath.Join(t.TempDir(), "gone.jsonl"), fixture("web.jsonl"))
	o.Since = "1m"
	must(t, o.Errors(context.Background()))
	contains(t, out.String(), "missing: ", "gone.jsonl (skipped)")
	contains(t, lastLine(out.String()), "no errors in the last 1m", "missing ")

	o, out, _ = opts(filepath.Join(t.TempDir(), "gone.jsonl"))
	must(t, o.Errors(context.Background()))
	contains(t, lastLine(out.String()), "no errors in the logs", "no log input could be read")
}

func TestJSONPassesLinesThrough(t *testing.T) {
	o, out, errOut := opts(fixture("app.jsonl"))
	o.JSON = true
	must(t, o.Errors(context.Background()))
	src, _ := os.ReadFile(fixture("app.jsonl"))
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if !bytes.Contains(src, []byte(l+"\n")) {
			t.Errorf("line changed on the way through: %s", l)
		}
	}
	if n := strings.Count(out.String(), "\n"); n != 2 {
		t.Errorf("want 2 lines, got %d", n)
	}
	contains(t, errOut.String(), "2 errors")
}

func TestTrace(t *testing.T) {
	o, out, _ := opts(both()...)
	must(t, o.Trace(context.Background(), "req_b"))
	s := out.String()
	contains(t, s, "trace req_b", "+0ms", "+100ms", "+200ms",
		"storage: lock wait 1200ms  pull 300ms  apply 50ms  push 900ms  other 150ms  refusals 2",
		"rank=librarian", "req_b: 4 lines across web, app over 200ms; outcome failed (internal)")
	lacks(t, s, "req_a", "req_c")
	if strings.Index(s, "request ") > strings.Index(s, "call ") {
		t.Errorf("the web request comes before the app call:\n%s", s)
	}

	o, out, _ = opts(both()...)
	must(t, o.Trace(context.Background(), "req_nope"))
	contains(t, lastLine(out.String()), "no lines carry request id req_nope in the logs")
}

func TestSlow(t *testing.T) {
	o, out, _ := opts(both()...)
	must(t, o.Slow(context.Background()))
	contains(t, out.String(), "lock wait 1200ms", "refusals 2", "lock skipped", "pull 2800ms",
		"2 calls over 2s in the logs; slowest search.query 3100ms (req_d)")
	lacks(t, out.String(), "req_a", "req_c")

	o, out, _ = opts(both()...)
	o.Over = time.Hour
	must(t, o.Slow(context.Background()))
	contains(t, lastLine(out.String()), "no calls over 1h in the logs")
}

func TestCalls(t *testing.T) {
	cases := []struct {
		name      string
		n         int
		workspace string
		caller    string
		want, not []string
	}{
		{"last two", 2, "", "", []string{"req_c", "req_d", "showing the last 2 of 4 calls"}, []string{"req_a", "req_b"}},
		{"by workspace", 50, "ws2", "", []string{"req_c", "1 call in the logs with workspace=ws2"}, []string{"req_d"}},
		{"by caller kind", 50, "", "human", []string{"req_d", "1 call in the logs with caller=human"}, []string{"req_c"}},
		{"nothing", 50, "nope", "", []string{"no calls in the logs with workspace=nope"}, []string{"req_"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o, out, _ := opts(both()...)
			o.N, o.Workspace, o.Caller = c.n, c.workspace, c.caller
			must(t, o.Calls(context.Background()))
			contains(t, out.String(), c.want...)
			lacks(t, out.String(), c.not...)
		})
	}
}

func TestStats(t *testing.T) {
	o, out, _ := opts(both()...)
	must(t, o.Stats(context.Background()))
	contains(t, out.String(), "note.write", "search.query", "2600ms", "refusals by code:", "no_write_grant",
		"4 calls in the logs across app; ok 2 refused 1 failed 1")

	o, out, _ = opts(both()...)
	o.Since = "1m"
	must(t, o.Stats(context.Background()))
	contains(t, lastLine(out.String()), "no calls in the last 1m")
}

func TestStdinEnvelopes(t *testing.T) {
	src, err := os.ReadFile(fixture("fly.jsonl"))
	must(t, err)

	o, out, _ := opts()
	o.Stdin, o.In = true, bytes.NewReader(src)
	must(t, o.Errors(context.Background()))
	contains(t, out.String(), "store_unreachable", "<- dial tcp", "read stdin; skipped 2 non-JSON lines")

	o, out, errOut := opts()
	o.Stdin, o.In, o.JSON = true, bytes.NewReader(src), true
	must(t, o.Calls(context.Background()))
	if got := strings.TrimSpace(out.String()); !strings.HasPrefix(got, `{"time": "2026-11-26T10:20:03Z"`) || strings.Contains(got, "instance") {
		t.Errorf("want the unwrapped line, got %s", got)
	}
	contains(t, errOut.String(), "1 call")
}

func TestRun(t *testing.T) {
	cases := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"errors", "--file", fixture("app.jsonl"), "--since", "all"}, 0, "2 errors"},
		{[]string{"trace", "req_b", "--file", fixture("app.jsonl")}, 0, "req_b: 2 lines"},
		{[]string{"trace", "--file", fixture("app.jsonl")}, 2, ""},
		{[]string{"errors", "--since", "yesterday"}, 2, ""},
		{[]string{"nonsense"}, 2, ""},
		{[]string{"help"}, 0, "usage: vthlog"},
	}
	for _, c := range cases {
		var out, errOut bytes.Buffer
		if code := Run(context.Background(), c.args, nil, &out, &errOut); code != c.code {
			t.Errorf("%v: exit %d, want %d (stderr %s)", c.args, code, c.code, errOut.String())
		}
		contains(t, out.String(), c.want)
	}
}

// TestReadsWhatObsWrites keeps the reader in step with the writer.
func TestReadsWhatObsWrites(t *testing.T) {
	var logs bytes.Buffer
	_, err := obs.Init(obs.Config{Service: "app", Version: "test", Out: &logs})
	must(t, err)
	ctx, c := obs.Begin(context.Background(), "mcp", "req_obs")
	c.Verb, c.Op, c.Workspace = "note", "write", "ws9"
	c.AddStorage(obs.Storage{LockWait: 3 * time.Millisecond, PushRefusals: 1})
	c.End(ctx, obs.E(obs.Internal, "apply", errors.New("boom")))

	o, out, _ := opts()
	o.Stdin, o.In = true, bytes.NewReader(logs.Bytes())
	must(t, o.Trace(context.Background(), "req_obs"))
	contains(t, out.String(), "note.write", "failed internal", "lock wait 3ms", "refusals 1",
		"<- boom", "TestReadsWhatObsWrites", "req_obs: 2 lines across app")
}
