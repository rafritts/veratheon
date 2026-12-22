package agenthub

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Devices lists connected devices (for sid, or all if sid==""), disambiguating duplicate names.
func (h *Hub) Devices(sid string) []*View {
	h.mu.Lock()
	defer h.mu.Unlock()
	var all []*View
	for _, v := range h.views {
		if v.Device != nil {
			all = append(all, v)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Order < all[j].Order })
	counts := map[string]int{}
	var out []*View
	for _, v := range all {
		low := strings.ToLower(v.Device.Name)
		counts[low]++
		if counts[low] > 1 {
			v.Name = fmt.Sprintf("%s %d", v.Device.Name, counts[low])
		} else {
			v.Name = v.Device.Name
		}
		if sid == "" || v.SID == sid {
			cp := *v
			out = append(out, &cp)
		}
	}
	return out
}

// Active returns the most recently used device on sid (or across the host if sid=="").
func (h *Hub) Active(sid string) *View {
	list := h.Devices(sid)
	var best *View
	for _, v := range list {
		if best == nil || v.LastUse.After(best.LastUse) || (v.LastUse.Equal(best.LastUse) && v.Order > best.Order) {
			best = v
		}
	}
	return best
}

// NoteInput updates line cleanliness and returns false if an agent draft was pre-empted by owner typing.
func (h *Hub) NoteInput(sid string, key any, kind, text string, enter, agent bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	var d *draftGuard
	if agent {
		d = h.drafts[sid]
	}
	if d != nil && (d.dropped || h.lines[sid] != d.since) {
		d.dropped = true
		return false
	}
	if v := h.views[key]; v != nil && !agent {
		now := time.Now()
		v.LastUse = now
		v.LastKey = now
	}
	prev := h.lines[sid]
	var next *LineState
	by := "owner"
	if agent {
		by = "agent"
	}
	switch kind {
	case "bytes":
		next = RawLine(prev)
	case "send":
		if enter {
			text += "\r"
		}
		next = NextLine(prev, text, by)
	default:
		next = NextLine(prev, text, by)
	}
	if next != nil && next != prev {
		h.lines[sid] = next
	}
	if d != nil {
		d.since = h.lines[sid]
	}
	return true
}

// SetLine sets sid's line state directly (e.g., "clean" on fresh shell).
func (h *Hub) SetLine(sid, state string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	tail := ""
	if state == "clean" {
		tail = "\r"
	}
	h.lines[sid] = &LineState{State: state, Tail: tail, At: time.Now()}
}

// LineOf returns the current LineState for sid.
func (h *Hub) LineOf(sid string) *LineState {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lines[sid]
}

func randID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
