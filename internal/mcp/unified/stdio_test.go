package unified

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStdioBridgeConcurrentAndCancel(t *testing.T) {
	slowStarted := make(chan struct{})
	slowCanceled := make(chan struct{})
	var mu sync.Mutex
	var seenFast bool

	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(req.Body)
		if strings.Contains(string(body), `"id":1`) {
			close(slowStarted)
			<-req.Context().Done()
			close(slowCanceled)
			return nil, req.Context().Err()
		}
		mu.Lock()
		seenFast = true
		mu.Unlock()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":2,"result":{"ok":true}}`)),
		}, nil
	})

	pr, pw := io.Pipe()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- RunStdio(context.Background(), StdioOptions{
			In:       pr,
			Out:      &out,
			Client:   &http.Client{Transport: rt},
			Endpoint: "http://127.0.0.1:8372/mcp",
			Token:    "tok",
		})
	}()

	_, _ = io.WriteString(pw, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ask","arguments":{"op":"answer"}}}`+"\n")
	select {
	case <-slowStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("slow call did not start")
	}

	// Send a second call while request 1 is blocked; it must finish without waiting.
	_, _ = io.WriteString(pw, `{"jsonrpc":"2.0","id":2,"method":"ping"}`+"\n")
	_, _ = io.WriteString(pw, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`+"\n")
	_ = pw.Close()

	select {
	case <-slowCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("notifications/cancelled did not cancel slow call")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunStdio: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunStdio did not exit")
	}
	mu.Lock()
	ok := seenFast
	mu.Unlock()
	if !ok || !strings.Contains(out.String(), `"id":2`) {
		t.Fatalf("expected fast call response while slow call was blocked, got %q", out.String())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
