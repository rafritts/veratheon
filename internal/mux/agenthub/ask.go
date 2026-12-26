package agenthub

import (
	"context"
	"sync"
	"time"
)

// AskAnswer is the owner's chosen tap reply to an Ask.
type AskAnswer struct {
	Index  int
	Label  string
	Device string
	At     time.Time
}

// Ask is one blocking question shown on the owner's device.
type Ask struct {
	ID        string
	SID       string
	Question  string
	Options   []string
	Kind      string
	By        map[string]any
	Danger    any
	Created   time.Time
	Answer    *AskAnswer
	Result    string
	answering bool
	onAnswer  func(*Ask)

	mu      sync.Mutex
	waiters []chan struct{}
}

func (a *Ask) args() map[string]any {
	return map[string]any{"id": a.ID, "question": a.Question, "options": a.Options, "kind": a.Kind, "danger": a.Danger}
}

func (a *Ask) closeWaiters() {
	a.mu.Lock()
	ws := a.waiters
	a.waiters = nil
	a.mu.Unlock()
	for _, ch := range ws {
		close(ch)
	}
}

// Ask creates a new question on sid and broadcasts it to devices viewing sid.
func (h *Hub) Ask(sid, question string, options []string, kind string, by map[string]any, danger any, onAnswer func(*Ask)) *Ask {
	h.pruneAsks()
	if kind == "" {
		kind = "choice"
	}
	a := &Ask{
		ID:       randID(),
		SID:      sid,
		Question: question,
		Options:  append([]string(nil), options...),
		Kind:     kind,
		By:       by,
		Danger:   danger,
		Created:  time.Now(),
		onAnswer: onAnswer,
	}
	h.mu.Lock()
	h.asks[a.ID] = a
	h.mu.Unlock()
	h.Broadcast(sid, "ask", a.args(), by)
	return a
}

func (h *Hub) onAnswer(key any, id string, choice int) {
	h.mu.Lock()
	v := h.views[key]
	a := h.asks[id]
	if v == nil || v.Device == nil || a == nil || a.Answer != nil || a.answering || a.SID != v.SID || choice < 0 || choice >= len(a.Options) {
		h.mu.Unlock()
		return
	}
	devName := v.Name
	if devName == "" {
		devName = v.Device.Name
	}
	ans := &AskAnswer{Index: choice, Label: a.Options[choice], Device: devName, At: time.Now()}
	a.answering = true
	cb := a.onAnswer
	var cbArg *Ask
	if cb != nil {
		cbArg = cloneAskLocked(a)
		cbArg.Answer = ans
	}
	h.mu.Unlock()

	h.Broadcast(a.SID, "ask-done", map[string]any{"id": a.ID, "label": a.Options[choice]}, nil)
	if cb != nil {
		cb(cbArg)
	}
	h.mu.Lock()
	a.Answer = ans
	if cbArg != nil {
		a.Result = cbArg.Result
	}
	a.answering = false
	h.mu.Unlock()
	a.closeWaiters()
}

func cloneAskLocked(a *Ask) *Ask {
	if a == nil {
		return nil
	}
	cp := &Ask{
		ID:       a.ID,
		SID:      a.SID,
		Question: a.Question,
		Options:  append([]string(nil), a.Options...),
		Kind:     a.Kind,
		By:       a.By,
		Danger:   a.Danger,
		Created:  a.Created,
		Result:   a.Result,
	}
	if a.Answer != nil {
		ans := *a.Answer
		cp.Answer = &ans
	}
	return cp
}

// AwaitAnswer waits up to wait for an answer to id. Consumes the answer once read.
func (h *Hub) AwaitAnswer(ctx context.Context, id string, wait time.Duration) *Ask {
	h.pruneAsks()
	h.mu.Lock()
	a := h.asks[id]
	if a == nil {
		h.mu.Unlock()
		return nil
	}
	if a.Answer != nil || wait <= 0 {
		if a.Answer != nil {
			delete(h.asks, id)
		}
		out := cloneAskLocked(a)
		h.mu.Unlock()
		return out
	}
	ch := make(chan struct{})
	a.mu.Lock()
	a.waiters = append(a.waiters, ch)
	a.mu.Unlock()
	h.mu.Unlock()

	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ch:
	case <-t.C:
		a.removeWaiter(ch)
	case <-ctx.Done():
		a.removeWaiter(ch)
	}
	h.mu.Lock()
	if a.Answer != nil {
		delete(h.asks, id)
	}
	out := cloneAskLocked(a)
	h.mu.Unlock()
	return out
}

func (a *Ask) removeWaiter(ch chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, w := range a.waiters {
		if w == ch {
			a.waiters = append(a.waiters[:i], a.waiters[i+1:]...)
			return
		}
	}
}

// GetAsk returns the ask record for id, or nil.
func (h *Hub) GetAsk(id string) *Ask {
	h.pruneAsks()
	h.mu.Lock()
	defer h.mu.Unlock()
	return cloneAskLocked(h.asks[id])
}

// OpenAsks returns all unanswered questions on sid.
func (h *Hub) OpenAsks(sid string) []*Ask {
	h.pruneAsks()
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []*Ask
	for _, a := range h.asks {
		if a.SID == sid && a.Answer == nil && !a.answering {
			out = append(out, cloneAskLocked(a))
		}
	}
	return out
}

// Withdraw cancels an open unanswered question atomically.
func (h *Hub) Withdraw(id string) bool {
	h.mu.Lock()
	a := h.asks[id]
	if a == nil || a.Answer != nil || a.answering {
		h.mu.Unlock()
		return false
	}
	delete(h.asks, id)
	h.mu.Unlock()
	h.Broadcast(a.SID, "ask-done", map[string]any{"id": id, "label": nil}, nil)
	a.closeWaiters()
	return true
}

func (h *Hub) pruneAsks() {
	now := time.Now()
	h.mu.Lock()
	var expired []string
	for id, a := range h.asks {
		if a.Answer == nil && !a.answering && now.Sub(a.Created) > askDuration {
			expired = append(expired, id)
		} else if a.Answer != nil && now.Sub(a.Answer.At) > answerKeep {
			delete(h.asks, id)
		}
	}
	h.mu.Unlock()
	for _, id := range expired {
		h.Withdraw(id)
	}
}
