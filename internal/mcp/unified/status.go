package unified

import (
	"context"
	"crypto/subtle"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mux/agenthub"
	"github.com/rafritts/veratheon/internal/mux/peers"
	"github.com/rafritts/veratheon/internal/mux/sessions"
	"github.com/rafritts/veratheon/internal/mux/tmux"
	"github.com/rafritts/veratheon/internal/mux/tty"
	"github.com/rafritts/veratheon/internal/obs"
)

const (
	inUseWindow = 2 * time.Minute
	askOpenMax  = 3
)

var (
	paneIDRe   = regexp.MustCompile(`^%\d{1,9}$`)
	tmuxEnvRe  = regexp.MustCompile(`^(.*),(\d+),\d+$`)
	ownerTyped = "The owner typed on the line at the cursor just now. Nothing was typed, so their text is kept."
)

type sessInfo struct {
	sessions.Session
	Key      string
	Verified bool
}

func (s *Server) listSessionsWithKeys(ctx context.Context) ([]sessInfo, error) {
	list, err := s.app.Sessions().List(ctx, true)
	if err != nil {
		return nil, err
	}
	keys, err := s.app.Sessions().SessionKeys(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]sessInfo, 0, len(list.Sessions))
	for _, item := range list.Sessions {
		if k := keys[item.ID]; k != "" {
			out = append(out, sessInfo{Session: item, Key: k})
		}
	}
	return out, nil
}

func (s *Server) verifyCallerSession(ctx context.Context, c Caller, sess *sessInfo) *sessInfo {
	if sess == nil || c.SessionToken == "" {
		return sess
	}
	secrets, err := s.app.Sessions().SessionSecrets(ctx)
	if err == nil {
		if want := secrets[sess.ID]; want != "" && len(want) == len(c.SessionToken) &&
			subtle.ConstantTimeCompare([]byte(c.SessionToken), []byte(want)) == 1 {
			cp := *sess
			cp.Verified = true
			return &cp
		}
	}
	return sess
}

func (s *Server) callerSession(ctx context.Context, c Caller, list []sessInfo) (*sessInfo, error) {
	if c.Session != "" {
		for i := range list {
			if list[i].Key == c.Session {
				return s.verifyCallerSession(ctx, c, &list[i]), nil
			}
		}
		shown := "?"
		if sessions.KeyRe.MatchString(c.Session) {
			shown = c.Session
		}
		return nil, obs.E(obs.NotFound, fmt.Sprintf("The session this agent was started in (VERATHEON_SESSION=%s) no longer exists on this host. Pass session=<id or name> (see terminal op=list).", shown), nil)
	}
	if paneIDRe.MatchString(c.Pane) {
		if m := tmuxEnvRe.FindStringSubmatch(c.Tmux); len(m) == 3 {
			rows, err := s.app.Tmux().RunFields(ctx, []string{"display-message", "-p", "-t", c.Pane}, []string{"socket_path", "pid", "session_id"})
			if err == nil && len(rows) > 0 && len(rows[0]) == 3 && rows[0][0] == m[1] && rows[0][1] == m[2] {
				for i := range list {
					if list[i].ID == rows[0][2] {
						return s.verifyCallerSession(ctx, c, &list[i]), nil
					}
				}
			}
		}
	}
	return nil, obs.E(obs.BadRequest, "This agent is not running in a Veratheon session that can be identified (VERATHEON_SESSION is unset). Pass session=<id or name> from terminal op=list.", nil)
}

func findSession(name string, list []sessInfo) (*sessInfo, error) {
	for i := range list {
		if list[i].Key == name || list[i].Name == name {
			return &list[i], nil
		}
	}
	var names []string
	for i := 0; i < len(list) && i < 20; i++ {
		names = append(names, list[i].Name)
	}
	shown := "none"
	if len(names) > 0 {
		shown = strings.Join(names, ", ")
	}
	return nil, obs.E(obs.NotFound, fmt.Sprintf("No session %q here. Sessions: %s (see terminal op=list).", trunc(name, 64), shown), nil)
}

func targetSession(args map[string]any, list []sessInfo, own *sessInfo, ownErr error) (*sessInfo, error) {
	if raw := strArg(args, "session"); raw != "" {
		return findSession(raw, list)
	}
	if own != nil {
		return own, nil
	}
	return nil, ownErr
}

func (s *Server) requireAgentControl() error {
	if !s.app.Hub().Enabled() {
		return obs.E(obs.NoWriteGrant, "No Grant on device/* or terminal/*: agent control is switched off on this host. Only the owner can turn it on, in Settings under Agents.", nil)
	}
	return nil
}

func (s *Server) requireTerminalWriteGrant(what, done string) error {
	if err := s.requireAgentControl(); err != nil {
		return err
	}
	if !s.app.Hub().Terminals() {
		return obs.E(obs.NoWriteGrant, fmt.Sprintf("No write Grant on terminal/*: %s is refused because agents typing in the owner's terminals is switched off on this host, so nothing was %s. Only the owner can turn it on, in Settings under Agents (\"Let agents type in my terminals\"). Ask the owner to turn it on or do this themselves; do not work around it.", what, done), nil)
	}
	return nil
}

func (s *Server) pickDevice(sid, name, scope string, list []sessInfo) (*agenthub.View, error) {
	hub := s.app.Hub()
	if name != "" {
		want := strings.ToLower(name)
		all := hub.Devices("")
		for _, v := range all {
			if strings.ToLower(v.Name) == want || (v.Device != nil && v.Device.ID == name) {
				if scope == "session" && v.SID != sid {
					otherName := "another session"
					for _, sess := range list {
						if sess.ID == v.SID {
							otherName = sess.Name
							break
						}
					}
					return nil, obs.E(obs.Conflict, fmt.Sprintf("%s is showing session %s, not this one. Bring it here first: terminal op=focus device=%s", v.Name, otherName, v.Name), nil)
				}
				return v, nil
			}
		}
		var names []string
		for _, v := range all {
			names = append(names, v.Name)
		}
		avail := "No device is open on this host."
		if len(names) > 0 {
			avail = "Devices: " + strings.Join(names, ", ")
		}
		return nil, obs.E(obs.NotFound, fmt.Sprintf("No device %q. %s (see enter op=devices).", trunc(name, 40), avail), nil)
	}
	if v := hub.Active(sid); v != nil {
		return v, nil
	}
	if scope == "host" {
		return hub.Active(""), nil
	}
	return nil, nil
}

func (s *Server) onDevice(ctx context.Context, v *agenthub.View, op string, args, by map[string]any) (any, error) {
	res, err := s.app.Hub().Command(ctx, v, op, args, by)
	if err != nil {
		return nil, obs.E(obs.Conflict, err.Error(), err)
	}
	return res, nil
}

func deviceLine(v *agenthub.View, withUse bool) string {
	name := v.Name
	if v.Device != nil && v.Device.Kind != "" && v.Device.Kind != v.Name {
		name += " (" + v.Device.Kind + ")"
	}
	parts := []string{name}
	if v.State.Cols > 0 {
		parts = append(parts, fmt.Sprintf("%d×%d", v.State.Cols, v.State.Rows))
	}
	if v.State.Theme != "" {
		parts = append(parts, v.State.Theme)
	}
	if withUse {
		if !v.LastUse.IsZero() && time.Since(v.LastUse) < inUseWindow {
			parts = append(parts, "in use")
		} else if !v.LastUse.IsZero() {
			parts = append(parts, fmtAgo(time.Since(v.LastUse)))
		} else if v.State.Visible {
			parts = append(parts, "open, not used yet")
		} else {
			parts = append(parts, "in the background")
		}
	}
	return strings.Join(parts, " · ")
}

func panelText(p *agenthub.PanelState, cwd, home string) string {
	if p == nil {
		return "the terminal"
	}
	where := tildePath(p.Path, home)
	if p.Path != "" && cwd != "" && strings.HasPrefix(p.Path, cwd+"/") {
		where = p.Path[len(cwd)+1:]
	}
	switch p.Kind {
	case "file":
		at := ""
		if p.Line > 0 {
			at = fmt.Sprintf(":%d", p.Line)
			if p.EndLine > 0 && p.EndLine != p.Line {
				at += fmt.Sprintf("-%d", p.EndLine)
			}
		}
		mode := p.Mode
		if mode == "" {
			mode = "view"
		}
		dirty := ""
		if p.Dirty {
			dirty = ", unsaved edits"
		}
		return fmt.Sprintf("%s%s  (%s%s)", where, at, mode, dirty)
	case "diff":
		return where + "  (diff)"
	case "changes":
		return "changed files"
	case "folder":
		if where == "" {
			where = "."
		}
		return "folder " + where
	case "text":
		return "the plain-text view"
	default:
		return p.Kind
	}
}

func (s *Server) statusBlock(ctx context.Context, sess *sessInfo, list []sessInfo, own *sessInfo, c Caller) string {
	hub := s.app.Hub()
	home := s.app.HomeDir()
	cwd := ""
	if sess != nil {
		cwd = s.app.Files().SessionCwd(ctx, sess.ID)
	}
	pad := func(k string) string { return fmt.Sprintf("  %-11s", k+":") }
	out := []string{"── Veratheon ───────────────────────────"}
	if sess == nil {
		out = append(out, pad("session")+"none (this agent is not in a Veratheon session)")
	} else {
		agTxt := ""
		if sess.Agent != nil {
			agTxt = "  (" + sess.Agent.Label + ")"
		}
		out = append(out, pad("session")+sess.Name+"  "+sess.Path+agTxt)
		if sess.Attention != nil {
			said := ""
			if sess.Attention.By == "agent" || hub.Terminals() || (own != nil && own.Verified && own.ID == sess.ID) {
				said = sess.Attention.Text
			}
			if said == "" {
				if sess.Attention.Kind == "bell" {
					said = "rang the bell"
				} else {
					said = "waiting for the owner"
				}
			}
			out = append(out, pad("wants you")+said)
		}
		if lbl := hub.Label(sess.ID); lbl != "" {
			out = append(out, pad("label")+lbl)
		}
		here := hub.Devices(sess.ID)
		act := hub.Active(sess.ID)
		if act != nil {
			out = append(out, pad("device")+deviceLine(act, true))
			acMode := "off"
			if act.State.Mode == "inline" {
				acMode = "on"
			}
			acSrc := ""
			if act.State.ACSession {
				acSrc = " (this session)"
			} else if act.State.Autocorrect == "auto" {
				acSrc = " (auto)"
			}
			out = append(out, pad("input")+"autocorrect "+acMode+acSrc)
			out = append(out, pad("showing")+panelText(act.State.Panel, cwd, home))
		} else {
			out = append(out, pad("device")+"none has this session open")
		}
		if keys := hub.KeysFor(sess.ID); len(keys) > 0 {
			labels := make([]string, len(keys))
			for i, k := range keys {
				labels[i] = k.Label
			}
			out = append(out, pad("keys")+strings.Join(labels, ", "))
		}
		for _, hc := range hub.HeldFor(sess.ID) {
			what := hc.Op
			if w, ok := hc.By["what"].(string); ok && w != "" {
				what = w
			}
			out = append(out, pad("held")+what+" (for the next device that opens this session)")
		}
		for _, a := range hub.OpenAsks(sess.ID) {
			out = append(out, fmt.Sprintf("%s%q (id %s)", pad("asking"), a.Question, a.ID))
		}
		for _, v := range here {
			if act == nil || v.Key != act.Key {
				out = append(out, pad("also")+deviceLine(v, true))
			}
		}
		for _, v := range hub.Devices("") {
			if v.SID == sess.ID {
				continue
			}
			otherName := "another session"
			for _, x := range list {
				if x.ID == v.SID {
					otherName = x.Name
					break
				}
			}
			out = append(out, pad("elsewhere")+deviceLine(v, true)+" · on "+otherName)
		}
	}
	if hub.Terminals() {
		out = append(out, pad("terminals")+"open (write Grant on terminal/*: run, send, draft, read other sessions)")
	} else {
		out = append(out, pad("terminals")+"closed (no write Grant on terminal/*; only the owner can open them in Settings under Agents)")
	}
	if r := s.app.Reach().Last(); r != nil {
		out = append(out, pad("reach")+peers.AgentText(r, s.app.Reach().Port()))
	} else {
		rs := s.app.Reach().Get(false)
		out = append(out, pad("reach")+peers.AgentText(&rs, s.app.Reach().Port()))
	}
	return strings.Join(out, "\n")
}

func (s *Server) lineClear(ctx context.Context, sid string, line *agenthub.LineState) string {
	if line == nil {
		return "Veratheon cannot tell whether the owner has typed something on the line at the cursor: it has not seen a line sent there since it started. Ask the owner to send or clear the line (or use ask), then try again."
	}
	if line.State == "owner" {
		return "The owner has typed on the line at the cursor and not sent it. Nothing was typed, so their text is kept."
	}
	if line.State == "agent" {
		return "An earlier draft is still on the line at the cursor, not sent. Nothing more was typed."
	}
	if s.typedOutside(ctx, sid, line.At.Add(-time.Second)) {
		return "A terminal attached outside the app has typed into this session since its line was last sent, so Veratheon cannot tell whether the line is clear. Nothing was typed."
	}
	return ""
}

func (s *Server) typedOutside(ctx context.Context, sid string, since time.Time) bool {
	mine := s.app.ControlPIDs()
	rows, err := s.app.Tmux().RunFields(ctx, []string{"list-clients", "-t", sid}, []string{"client_pid", "client_activity"})
	if err != nil {
		return false
	}
	sinceSec := since.Unix()
	for _, r := range rows {
		if len(r) < 2 {
			continue
		}
		pid, _ := strconv.Atoi(r[0])
		act, _ := strconv.ParseInt(r[1], 10, 64)
		if !mine[pid] && act > sinceSec {
			return true
		}
	}
	return false
}

func (s *Server) atPassword(ctx context.Context, sid string) bool {
	rows, err := s.app.Tmux().RunFields(ctx, []string{"display-message", "-p", "-t", sid}, []string{"pane_tty"})
	if err != nil || len(rows) == 0 || len(rows[0]) == 0 {
		return false
	}
	m, ok := tty.Read(ctx, rows[0][0])
	return ok && m.Canon && !m.Echo
}

func (s *Server) settled(ctx context.Context, sid string) {
	t0 := time.Now()
	last := ""
	since := t0
	for {
		shot, err := s.app.Tmux().Run(ctx, []string{"capture-pane", "-p", "-t", sid}, tmux.RunOpts{})
		if err != nil {
			return
		}
		now := time.Now()
		if shot != last {
			last = shot
			since = now
		}
		if now.Sub(t0) >= 1500*time.Millisecond || (now.Sub(t0) >= 150*time.Millisecond && now.Sub(since) >= 120*time.Millisecond) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(40 * time.Millisecond):
		}
	}
}

func whoLabel(c Caller, own *sessInfo) string {
	if own != nil && own.Agent != nil && own.Agent.Label != "" {
		return own.Agent.Label
	}
	if named, ok := agenthub.CleanText(c.Client, 32, false); ok && named != "" {
		return named + " (self-named)"
	}
	return "An agent"
}

func byMap(who, what string) map[string]any { return map[string]any{"agent": who, "what": what} }
func plural(n int, w string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", w)
	}
	return fmt.Sprintf("%d %ss", n, w)
}

func fmtAgo(d time.Duration) string {
	if d < 90*time.Second {
		return "just now"
	}
	if d < time.Hour {
		return fmt.Sprintf("idle %d min", int(d.Minutes()+0.5))
	}
	return fmt.Sprintf("idle %d h", int(d.Hours()+0.5))
}

func tildePath(p, home string) string {
	if p == home {
		return "~"
	}
	if home != "" && strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

func trunc(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func strArg(args map[string]any, k string) string {
	if v, ok := args[k].(string); ok {
		return v
	}
	return ""
}

func intArg(args map[string]any, k string) (int, bool, bool) {
	v, exists := args[k]
	if !exists || v == nil {
		return 0, false, true
	}
	switch x := v.(type) {
	case float64:
		if float64(int(x)) != x {
			return 0, true, false
		}
		return int(x), true, true
	case int:
		return x, true, true
	default:
		return 0, true, false
	}
}
