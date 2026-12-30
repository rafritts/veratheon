package agenthub

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

// Command sends an agent RPC op to view v and waits for its reply.
func (h *Hub) Command(ctx context.Context, v *View, op string, args, by map[string]any) (any, error) {
	h.mu.Lock()
	live, ok := h.views[v.Key]
	if !ok {
		h.mu.Unlock()
		return nil, obs.E(obs.NotFound, "That device is no longer connected.", nil)
	}
	h.seq++
	n := h.seq
	pr := &pendingReply{viewKey: v.Key, ch: make(chan replyResult, 1)}
	h.waiting[n] = pr
	sender := live.Sender
	h.mu.Unlock()

	msg, _ := json.Marshal(map[string]any{"t": "agent", "n": n, "op": op, "args": args, "by": by})
	if err := sender.SendText(msg); err != nil {
		h.mu.Lock()
		delete(h.waiting, n)
		h.mu.Unlock()
		return nil, obs.E(obs.NotFound, "That device is no longer connected.", err)
	}
	t := time.NewTimer(replyTimeout)
	defer t.Stop()
	select {
	case res := <-pr.ch:
		if !res.ok {
			if res.errMsg == "" {
				res.errMsg = "The device refused."
			}
			return nil, obs.E(obs.BadRequest, res.errMsg, nil)
		}
		return res.result, nil
	case <-t.C:
		h.mu.Lock()
		delete(h.waiting, n)
		h.mu.Unlock()
		return nil, fmt.Errorf("%s did not answer in time.", v.Name)
	case <-ctx.Done():
		h.mu.Lock()
		delete(h.waiting, n)
		h.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (h *Hub) onReply(key any, n int, ok bool, errMsg string, result any) {
	h.mu.Lock()
	pr := h.waiting[n]
	if pr == nil || pr.viewKey != key {
		h.mu.Unlock()
		return
	}
	delete(h.waiting, n)
	h.mu.Unlock()
	if !ok {
		if cleaned, valid := CleanText(errMsg, 1000, false); valid {
			errMsg = cleaned
		} else {
			errMsg = "The device refused."
		}
	}
	pr.ch <- replyResult{ok: ok, errMsg: errMsg, result: result}
}

// Broadcast pushes a fire-and-forget agent event to all devices on sid (or all if sid=="").
func (h *Hub) Broadcast(sid, op string, args, by map[string]any) {
	msg, _ := json.Marshal(map[string]any{"t": "agent", "n": 0, "op": op, "args": args, "by": by})
	for _, v := range h.Devices(sid) {
		_ = v.Sender.SendText(msg)
	}
}

// Hold queues a show op for up to 2 minutes until a device opens sid.
func (h *Hub) Hold(sid, op string, args, by map[string]any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	var kept []HeldCmd
	for _, hc := range h.held[sid] {
		if hc.Until.After(now) && hc.Op != op {
			kept = append(kept, hc)
		}
	}
	kept = append(kept, HeldCmd{Op: op, Args: args, By: by, Until: now.Add(holdDuration)})
	if len(kept) > 3 {
		kept = kept[len(kept)-3:]
	}
	h.held[sid] = kept
}

func (h *Hub) SetLabel(sid, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if text == "" {
		delete(h.labels, sid)
	} else {
		h.labels[sid] = text
	}
}

func (h *Hub) Label(sid string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.labels[sid]
}

func (h *Hub) SetKeys(sid string, list []KeySpec) {
	h.mu.Lock()
	if len(list) == 0 {
		delete(h.keys, sid)
	} else {
		h.keys[sid] = list
	}
	h.mu.Unlock()
	h.Broadcast(sid, "keys", map[string]any{"keys": list}, nil)
}

func (h *Hub) Keep(live map[string]bool) {
	h.mu.Lock()
	for sid := range h.labels {
		if !live[sid] {
			delete(h.labels, sid)
		}
	}
	for sid := range h.keys {
		if !live[sid] {
			delete(h.keys, sid)
		}
	}
	for sid := range h.lines {
		if !live[sid] {
			delete(h.lines, sid)
		}
	}
	for sid := range h.held {
		if !live[sid] {
			delete(h.held, sid)
		}
	}
	h.mu.Unlock()
}

func (h *Hub) Note(agent, session, action string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.actions = append(h.actions, ActionLogEntry{At: time.Now().UnixMilli(), Agent: agent, Session: session, Action: action})
	if len(h.actions) > logMax {
		h.actions = h.actions[len(h.actions)-logMax:]
	}
}

func (h *Hub) Log() []ActionLogEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]ActionLogEntry, len(h.actions))
	for i := range h.actions {
		out[i] = h.actions[len(h.actions)-1-i]
	}
	return out
}

func (h *Hub) NoteCaller(agent, session string) {
	name, ok := CleanText(agent, 48, false)
	if !ok {
		name = "An agent"
	}
	sess, _ := CleanText(session, 64, false)
	now := time.Now()
	nowMs := now.UnixMilli()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.callers) >= callersMax {
		cutoff := now.Add(-callersWindow).UnixMilli()
		for k, v := range h.callers {
			if v.At < cutoff {
				delete(h.callers, k)
			}
		}
		for len(h.callers) >= callersMax*2 {
			oldestKey := ""
			var oldestAt int64
			for k, v := range h.callers {
				if oldestKey == "" || v.At < oldestAt {
					oldestKey = k
					oldestAt = v.At
				}
			}
			if oldestKey == "" {
				break
			}
			delete(h.callers, oldestKey)
		}
	}
	c := h.callers[name]
	if c == nil {
		c = &CallerSummary{Agent: name}
		h.callers[name] = c
	}
	c.Session = sess
	c.At = nowMs
	c.Calls++
}

func (h *Hub) Callers() []CallerSummary {
	h.mu.Lock()
	defer h.mu.Unlock()
	cutoff := time.Now().Add(-callersWindow).UnixMilli()
	var out []CallerSummary
	for _, c := range h.callers {
		if c.At >= cutoff {
			out = append(out, *c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At > out[j].At })
	if len(out) > callersMax {
		out = out[:callersMax]
	}
	return out
}
