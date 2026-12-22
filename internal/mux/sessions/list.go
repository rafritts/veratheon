package sessions

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mux/agents"
	"github.com/rafritts/veratheon-tyrant/internal/mux/attention"
	"github.com/rafritts/veratheon-tyrant/internal/mux/preview"
	"github.com/rafritts/veratheon-tyrant/internal/mux/tmux"
)

// List returns the owned sessions with active agent detection, previews, and attention.
func (s *Store) List(ctx context.Context, fresh bool) (ListResult, error) {
	if !fresh {
		s.cacheMu.Lock()
		if s.cache != nil && time.Since(s.cacheAt) < listCacheTTL {
			cp := *s.cache
			s.cacheMu.Unlock()
			return cp, nil
		}
		s.cacheMu.Unlock()
	}

	var (
		wg       sync.WaitGroup
		sessRows [][]string
		sessErr  error
		winRows  [][]string
		paneRows [][]string
		ptable   *agents.Table
		cliRows  [][]string
	)
	wg.Add(5)
	go func() {
		defer wg.Done()
		sessRows, sessErr = s.Owned(ctx, "session_name", "session_attached", "session_created")
	}()
	go func() {
		defer wg.Done()
		winRows, _ = s.tmux.RunFields(ctx, []string{"list-windows", "-a"}, []string{"session_id", "window_activity", "window_bell_flag", "window_active"})
	}()
	go func() {
		defer wg.Done()
		paneRows, _ = s.tmux.RunFields(ctx, []string{"list-panes", "-a"}, []string{"session_id", "window_active", "pane_active", "pane_id", "pane_current_command", "pane_current_path", "pane_pid", "pane_title", "cursor_y", "pane_height", "alternate_on"})
	}()
	go func() {
		defer wg.Done()
		ptable = agents.ProcessTable(ctx)
	}()
	go func() {
		defer wg.Done()
		cliRows, _ = s.tmux.RunFields(ctx, []string{"list-clients"}, []string{"session_id", "client_pid"})
	}()
	wg.Wait()
	if sessErr != nil {
		return ListResult{}, sessErr
	}

	type paneMeta struct {
		paneID string
		screen preview.Input
	}
	byID := make(map[string]*Session, len(sessRows))
	pmeta := make(map[string]*paneMeta, len(sessRows))
	liveIDs := make(map[string]bool, len(sessRows))

	for _, r := range sessRows {
		if len(r) < 4 {
			continue
		}
		id := r[0]
		att, _ := strconv.Atoi(r[2])
		cr, _ := strconv.ParseInt(r[3], 10, 64)
		var attEntry *attention.State
		if s.attention != nil {
			attEntry = s.attention.Get(id)
		}
		var lbl *string
		if s.hub != nil {
			if l := s.hub.Label(id); l != "" {
				lbl = &l
			}
		}
		liveIDs[id] = true
		byID[id] = &Session{
			ID:        id,
			Name:      r[1],
			Attached:  att,
			Created:   cr * 1000,
			Preview:   []string{},
			Attention: attEntry,
			Label:     lbl,
		}
	}
	if s.hub != nil {
		s.hub.Keep(liveIDs)
	}
	if s.attention != nil {
		listeners := s.attention.PIDs()
		for _, r := range cliRows {
			if len(r) < 2 {
				continue
			}
			if sess := byID[r[0]]; sess != nil {
				if pid, _ := strconv.Atoi(r[1]); listeners[pid] && sess.Attached > 0 {
					sess.Attached--
				}
			}
		}
	}
	for _, r := range winRows {
		if len(r) < 3 {
			continue
		}
		sess := byID[r[0]]
		if sess == nil {
			continue
		}
		if act, _ := strconv.ParseInt(r[1], 10, 64); act*1000 > sess.Activity {
			sess.Activity = act * 1000
		}
		if r[2] == "1" {
			sess.Bell = true
		}
	}
	for _, r := range paneRows {
		if len(r) < 11 || r[1] != "1" || r[2] != "1" {
			continue
		}
		sess := byID[r[0]]
		if sess == nil {
			continue
		}
		paneID, cmd, cwd := r[3], r[4], r[5]
		pid, _ := strconv.Atoi(r[6])
		title := r[7]
		cy, _ := strconv.Atoi(r[8])
		h, _ := strconv.Atoi(r[9])
		alt := r[10] == "1"
		sess.Command = cmd
		sess.Cwd = cwd
		sess.Path = tildePath(cwd, s.home)
		ag := agents.ForPID(ptable, pid)
		if ag != nil {
			ai := &AgentInfo{ID: ag.ID, Label: ag.Label, Icon: ag.Icon, IconLight: ag.IconLight}
			if sc, ok := s.markScales[ag.ID]; ok {
				ai.Scale = sc
			}
			sess.Agent = ai
		}
		sess.Title = CleanTitle(title, s.hostShort, ag)
		agentID := ""
		if ag != nil {
			agentID = ag.ID
		}
		pmeta[r[0]] = &paneMeta{
			paneID: paneID,
			screen: preview.Input{Agent: agentID, Command: cmd, CursorY: cy, Height: h, Alternate: alt},
		}
	}

	var pwg sync.WaitGroup
	livePanes := map[string]bool{}
	for id, sess := range byID {
		pm := pmeta[id]
		if pm == nil || pm.paneID == "" {
			continue
		}
		livePanes[pm.paneID] = true
		pwg.Add(1)
		go func(sess *Session, pm *paneMeta) {
			defer pwg.Done()
			text, err := s.tmux.Run(ctx, []string{"capture-pane", "-p", "-S", fmt.Sprintf("-%d", previewHistory), "-t", pm.paneID}, tmux.RunOpts{})
			if err != nil {
				return
			}
			in := pm.screen
			in.Text = text
			lines := preview.For(in)
			if picked := s.previews.Pick(pm.paneID, in.Agent+":"+in.Command, lines); picked != nil {
				sess.Preview = picked
			}
		}(sess, pm)
	}
	pwg.Wait()
	s.previews.Keep(livePanes)

	list := make([]Session, 0, len(byID))
	for _, sess := range byID {
		list = append(list, *sess)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Created < list[j].Created })
	res := ListResult{Now: time.Now().UnixMilli(), Sessions: list}
	s.cacheMu.Lock()
	s.cache = &res
	s.cacheAt = time.Now()
	s.cacheMu.Unlock()
	return res, nil
}
