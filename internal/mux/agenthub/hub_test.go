package agenthub

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

type fakeSender struct{ msgs [][]byte }

func (f *fakeSender) SendText(b []byte) error {
	f.msgs = append(f.msgs, append([]byte(nil), b...))
	return nil
}

func TestLineRuleAndAskFlow(t *testing.T) {
	st := NextLine(nil, "echo hi\r", "owner")
	if st.State != "clean" {
		t.Fatalf("bare enter should be clean, got %+v", st)
	}
	st = NextLine(st, "partial", "owner")
	if st.State != "owner" {
		t.Fatalf("typed text should be owner, got %+v", st)
	}
	st = NextLine(st, "\\", "owner")
	st = NextLine(st, "\r", "owner")
	if st.State != "owner" {
		t.Fatalf("backslash+enter should remain owner, got %+v", st)
	}

	h := New(t.TempDir())
	fs := &fakeSender{}
	h.AddView(fs, fs, "$1")
	stateMsg, _ := json.Marshal(map[string]any{"t": "agent-state", "device": map[string]any{"id": "d1", "name": "iPhone"}, "state": map[string]any{"cols": 54, "rows": 38}})
	h.HandleMessage(fs, stateMsg)

	ask := h.Ask("$1", "Ship it?", []string{"Yes", "No"}, "confirm", nil, nil, nil)
	go func() {
		time.Sleep(10 * time.Millisecond)
		ansMsg, _ := json.Marshal(map[string]any{"t": "agent-answer", "id": ask.ID, "choice": 0})
		h.HandleMessage(fs, ansMsg)
	}()
	got := h.AwaitAnswer(context.Background(), ask.ID, time.Second)
	if got == nil || got.Answer == nil || got.Answer.Label != "Yes" {
		t.Fatalf("unexpected ask answer: %+v", got)
	}
}
