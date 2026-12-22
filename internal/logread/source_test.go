package logread

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func callLine(t time.Time, id string) string {
	return fmt.Sprintf(`{"time":%q,"level":"INFO","service":"app","event":"call","request_id":%q,"verb":"note","op":"read","outcome":"ok","code":"ok","duration_ms":1}`,
		t.UTC().Format(time.RFC3339Nano), id)
}

// A big file is entered near --since rather than read from the top, and the
// result is the same as reading every line.
func TestSinceSeeksIntoBigFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.jsonl")
	var b strings.Builder
	start := now.Add(-10 * time.Hour)
	const n = 20000
	for i := range n {
		b.WriteString(callLine(start.Add(time.Duration(i)*time.Second), fmt.Sprintf("req_%d", i)))
		b.WriteByte('\n')
	}
	must(t, os.WriteFile(path, []byte(b.String()), 0o644))

	since := start.Add(15000 * time.Second)
	f, err := os.Open(path)
	must(t, err)
	defer func() { _ = f.Close() }()
	info, _ := f.Stat()
	off := seekSince(f, info.Size(), since)
	if off == 0 || off > info.Size() {
		t.Fatalf("expected a seek into the file, got offset %d of %d", off, info.Size())
	}
	_, at, ok := lineAfter(f, off, info.Size())
	if !ok || !at.Before(since) && !at.Equal(since) || since.Sub(at) > time.Minute {
		t.Fatalf("landed at %v for since %v", at, since)
	}

	o, _, _ := opts(path)
	got := 0
	_, err = o.scan(context.Background(), since, nil, func(*Line) bool { got++; return true })
	must(t, err)
	if got != n-15000 {
		t.Fatalf("want %d lines at or after since, got %d", n-15000, got)
	}
}

func TestParse(t *testing.T) {
	cases := []struct {
		in   string
		ok   bool
		want string // the event of the decoded line
	}{
		{`{"event":"call","time":"2026-11-26T10:00:00Z"}`, true, "call"},
		{`{"timestamp":"2026-11-26T10:00:00Z","message":"{\"event\":\"error\"}"}`, true, "error"},
		{`{"timestamp":"2026-11-26T10:00:00Z","message":"Starting machine"}`, false, ""},
		{`{"message":{"event":"call"}}`, true, "call"},
		{`plain text`, false, ""},
		{`{"broken":`, false, ""},
		{"   ", false, ""},
	}
	for _, c := range cases {
		l, ok := parse([]byte(c.in), "x")
		if ok != c.ok || (ok && l.Event() != c.want) {
			t.Errorf("parse(%s) = %v %q, want %v %q", c.in, ok, l.Event(), c.ok, c.want)
		}
	}
	l, _ := parse([]byte(`{"timestamp":"2026-11-26T10:00:00Z","message":"{\"event\":\"error\"}"}`), "x")
	if !l.Time.Equal(time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("an inner line without a time takes the envelope's, got %v", l.Time)
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func waitFor(t *testing.T, buf *syncBuf, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(buf.String(), want) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("never saw %q in:\n%s", want, buf.String())
}

func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	must(t, err)
	_, err = f.WriteString(s)
	must(t, err)
	must(t, f.Close())
}

func TestTailFollowsGrowthTruncationAndRotation(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "app.jsonl")
	late := filepath.Join(dir, "late.jsonl")
	appendTo(t, app, callLine(now, "req_old")+"\n")

	buf := &syncBuf{}
	o, _, _ := opts(app, late)
	o.Out = buf
	o.Verb = "note"
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- o.Tail(ctx) }()
	waitFor(t, buf, "missing "+o.display(late))

	appendTo(t, app, callLine(now, "req_grow")+"\ngarbage\n")
	waitFor(t, buf, "req_grow")

	must(t, os.WriteFile(app, []byte(callLine(now, "req_trunc")+"\n"), 0o644))
	waitFor(t, buf, "req_trunc")

	// Written just before the rename, so most likely unread when it happens.
	appendTo(t, app, callLine(now, "req_tail_of_old")+"\n")
	must(t, os.Rename(app, app+".1"))
	appendTo(t, app, callLine(now, "req_rotated")+"\n")
	waitFor(t, buf, "req_rotated")

	appendTo(t, late, callLine(now, "req_late")+"\n")
	waitFor(t, buf, "req_late")

	appendTo(t, app, strings.Replace(callLine(now, "req_filtered"), `"verb":"note"`, `"verb":"search"`, 1)+"\n")
	appendTo(t, app, callLine(now, "req_after")+"\n")
	waitFor(t, buf, "req_after")

	cancel()
	must(t, <-done)
	s := buf.String()
	lacks(t, s, "req_old", "req_filtered")
	contains(t, s, "req_tail_of_old", "tail stopped: 6 lines shown; skipped 1 non-JSON lines")
}

func TestTailStdin(t *testing.T) {
	o, out, _ := opts()
	o.Stdin = true
	o.In = strings.NewReader(callLine(now, "req_1") + "\nnope\n" + callLine(now, "req_2") + "\n")
	o.Outcome = "failed"
	must(t, o.Tail(context.Background()))
	lacks(t, out.String(), "req_1")
	contains(t, out.String(), "following stdin with outcome=failed", "tail stopped: 0 lines shown; skipped 1 non-JSON lines")
}
