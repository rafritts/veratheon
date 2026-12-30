package attention

import (
	"bufio"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mux/agents"
	"github.com/rafritts/veratheon/internal/mux/tmux"
)

func (t *Tracker) syncLoop() {
	t.syncOnce()
	tk := time.NewTicker(syncEvery)
	defer tk.Stop()
	for {
		select {
		case <-t.ctx.Done():
			return
		case <-tk.C:
			t.syncOnce()
		}
	}
}

func (t *Tracker) syncOnce() {
	if t.ctx.Err() != nil {
		return
	}
	ids, err := t.ownedIDs(t.ctx)
	if err != nil {
		return
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		return
	}
	var toWatch []string
	for id := range want {
		if _, ok := t.sessions[id]; !ok {
			toWatch = append(toWatch, id)
		}
	}
	var toDrop []*tmux.ControlProcess
	for id, s := range t.sessions {
		if !want[id] {
			if s.proc != nil {
				toDrop = append(toDrop, s.proc)
			}
			delete(t.sessions, id)
		}
	}
	var pending []string
	for id, s := range t.sessions {
		if s.att != nil {
			pending = append(pending, id)
		}
	}
	t.mu.Unlock()

	for _, id := range toWatch {
		t.watch(id)
	}
	for _, p := range toDrop {
		p.Close()
	}
	for _, sid := range pending {
		typed := t.clientInput(sid)
		t.mu.Lock()
		s := t.sessions[sid]
		clearIt := s != nil && s.att != nil && typed.UnixMilli() > s.att.At
		t.mu.Unlock()
		if clearIt {
			t.clear(sid, "")
		}
	}
}

func (t *Tracker) watch(sid string) {
	t.mu.Lock()
	if t.stopped || t.sessions[sid] != nil {
		t.mu.Unlock()
		return
	}
	sw := &sessWatch{sid: sid, panes: map[string]*paneActivity{}}
	t.sessions[sid] = sw
	t.mu.Unlock()

	proc, err := t.tm.ControlClient([]string{"attach-session", "-f", "ignore-size", "-t", sid})
	if err != nil {
		t.mu.Lock()
		if t.sessions[sid] == sw {
			delete(t.sessions, sid)
		}
		t.mu.Unlock()
		return
	}
	t.mu.Lock()
	if t.stopped || t.sessions[sid] != sw {
		if t.sessions[sid] == sw {
			delete(t.sessions, sid)
		}
		t.mu.Unlock()
		proc.Close()
		_ = proc.Stdout.Close()
		go func() { _ = proc.Cmd.Wait() }()
		return
	}
	sw.proc = proc
	t.mu.Unlock()

	go func() {
		defer func() {
			_ = proc.Cmd.Wait()
			t.mu.Lock()
			for _, p := range sw.panes {
				if p.timer != nil {
					p.timer.Stop()
				}
			}
			hadAtt := sw.att != nil
			if t.sessions[sid] == sw {
				delete(t.sessions, sid)
			}
			t.mu.Unlock()
			if hadAtt {
				t.emit()
			}
		}()
		r := bufio.NewReaderSize(proc.Stdout, 32*1024)
		inBlock := false
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 && line[0] == '%' {
				if line[len(line)-1] == '\n' {
					line = line[:len(line)-1]
				}
				s := string(line)
				if inBlock {
					if strings.HasPrefix(s, "%end ") || strings.HasPrefix(s, "%error ") {
						inBlock = false
					}
				} else if strings.HasPrefix(s, "%begin ") {
					inBlock = true
				} else if out, ok := tmux.ParseOutput(line); ok {
					t.onOutput(sw, out.Pane, tmux.UnescapeOctal(out.Data))
				} else if strings.HasPrefix(s, "%session-changed ") {
					parts := strings.Split(s, " ")
					if len(parts) > 1 && parts[1] != sid {
						proc.Close()
					}
				} else if strings.HasPrefix(s, "%exit") {
					proc.Close()
				}
			}
			if err != nil {
				return
			}
		}
	}()
}

func (t *Tracker) onOutput(sw *sessWatch, pane string, data []byte) {
	t.mu.Lock()
	p := sw.panes[pane]
	if p == nil {
		p = &paneActivity{}
		p.scanner = NewScanner(func(ev Event) { t.scheduleEvent(sw, pane, ev) })
		sw.panes[pane] = p
	}
	now := time.Now()
	if p.lastOut.IsZero() || now.Sub(p.lastOut) > quietDuration {
		p.runStart = now
	}
	p.lastOut = now
	if p.timer == nil {
		p.timer = time.AfterFunc(quietDuration, func() { t.quietCheck(sw, pane) })
	}
	base := p.runStart
	if sw.lastInput.After(base) {
		base = sw.lastInput
	}
	clearIdle := sw.att != nil && sw.att.Kind == "idle" && sw.att.pane == pane && now.Sub(base) >= minWork
	sc := p.scanner
	t.mu.Unlock()
	if clearIdle {
		t.clear(sw.sid, "idle")
	}
	sc.Push(data)
}

func (t *Tracker) quietCheck(sw *sessWatch, pane string) {
	t.mu.Lock()
	if t.sessions[sw.sid] != sw {
		t.mu.Unlock()
		return
	}
	p := sw.panes[pane]
	if p == nil {
		t.mu.Unlock()
		return
	}
	p.timer = nil
	since := time.Since(p.lastOut)
	if since < quietDuration {
		p.timer = time.AfterFunc(quietDuration-since, func() { t.quietCheck(sw, pane) })
		t.mu.Unlock()
		return
	}
	end := p.lastOut
	base := p.runStart
	if sw.lastInput.After(base) {
		base = sw.lastInput
	}
	if end.Sub(base) < minWork || t.viewedLocked(sw.sid) || p.deciding {
		t.mu.Unlock()
		return
	}
	p.deciding = true
	t.mu.Unlock()

	defer func() {
		t.mu.Lock()
		p.deciding = false
		t.mu.Unlock()
	}()

	agent := t.agentIn(pane)
	if agent == nil {
		return
	}
	typed := t.clientInput(sw.sid)
	t.mu.Lock()
	stillHere := t.sessions[sw.sid] == sw
	if typed.After(base) {
		base = typed
	}
	sameEnd := p.lastOut.Equal(end)
	t.mu.Unlock()
	if !stillHere || end.Sub(base) < minWork || !sameEnd {
		return
	}
	t.raise(sw.sid, State{Kind: "idle", Agent: agent.Label, pane: pane})
}

func (t *Tracker) scheduleEvent(sw *sessWatch, pane string, ev Event) {
	t.mu.Lock()
	if t.stopped || t.sessions[sw.sid] != sw || t.viewedLocked(sw.sid) {
		t.mu.Unlock()
		return
	}
	if ev.Kind == "bell" {
		if time.Since(sw.lastInput) < inputGrace || sw.bellPending || sw.att != nil {
			t.mu.Unlock()
			return
		}
		sw.bellPending = true
		t.mu.Unlock()
		go t.handleBell(sw, pane)
		return
	}
	now := time.Now()
	if !sw.lastNotify.IsZero() && now.Sub(sw.lastNotify) < notifyCooldown {
		t.mu.Unlock()
		return
	}
	sw.lastNotify = now
	t.mu.Unlock()
	t.raise(sw.sid, State{Kind: "notify", Text: ev.Text, pane: pane})
}

func (t *Tracker) handleBell(sw *sessWatch, pane string) {
	defer func() {
		t.mu.Lock()
		sw.bellPending = false
		t.mu.Unlock()
	}()
	if time.Since(t.clientInput(sw.sid)) < inputGrace+time.Second {
		return
	}
	t.raise(sw.sid, State{Kind: "bell", pane: pane})
}

func (t *Tracker) clientInput(sid string) time.Time {
	rows, err := t.tm.RunFields(t.ctx, []string{"list-clients", "-t", sid}, []string{"client_pid", "client_activity"})
	if err != nil {
		return time.Time{}
	}
	t.mu.Lock()
	own := 0
	if s := t.sessions[sid]; s != nil {
		own = s.proc.PID()
	}
	ignoreFn := t.ignorePIDs
	t.mu.Unlock()
	var ignored map[int]bool
	if ignoreFn != nil {
		ignored = ignoreFn()
	}
	var latest int64
	for _, r := range rows {
		if len(r) < 2 {
			continue
		}
		pid, _ := strconv.Atoi(r[0])
		if pid == 0 || pid == own || ignored[pid] {
			continue
		}
		if sec, err := strconv.ParseInt(r[1], 10, 64); err == nil && sec > latest {
			latest = sec
		}
	}
	if latest == 0 {
		return time.Time{}
	}
	return time.Unix(latest, 0)
}

func (t *Tracker) agentIn(pane string) *agents.Agent {
	out, err := t.tm.Run(t.ctx, []string{"display-message", "-p", "-t", pane, "#{pane_pid}"}, tmux.RunOpts{})
	if err != nil {
		return nil
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(out))
	if pid <= 0 {
		return nil
	}
	return agents.ForPID(agents.ProcessTable(t.ctx), pid)
}
