package unified

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/rafritts/veratheon-tyrant/internal/mux/agenthub"
	"github.com/rafritts/veratheon-tyrant/internal/mux/sessions"
	"github.com/rafritts/veratheon-tyrant/internal/mux/tmux"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

const terminalHelp = `terminal — manage tmux sessions and run/read/send shell commands.
Ops:
  list    — list owned sessions on this host
  new     — start an empty shell session (name?, cwd?)
  run     — start a session running cmd (cmd, name?, cwd?) [requires write Grant on terminal/*]
  send    — type text into another session (session, text?, enter?=true) [requires write Grant on terminal/*]
  read    — read last N lines of a session (session?, lines?=60) [other sessions require write Grant on terminal/*]
  rename  — rename a session (session?, name)
  label   — set or clear a session row label (session?, text?)
  focus   — switch the owner's device to a session (session?, device?)
  close   — ask the owner on their device to confirm closing another session (session)`

func (s *Server) handleTerminal(ctx context.Context, c Caller, op string, args map[string]any) (string, bool, error) {
	if op == "help" || op == "" {
		return terminalHelp, false, nil
	}
	if err := s.requireAgentControl(); err != nil {
		return "", false, err
	}
	list, err := s.listSessionsWithKeys(ctx)
	if err != nil {
		return "", false, err
	}
	own, ownErr := s.callerSession(ctx, c, list)
	who := whoLabel(c, own)
	ownName := ""
	if own != nil {
		ownName = own.Name
	}
	s.app.Hub().NoteCaller(who, ownName)

	switch op {
	case "list":
		if len(list) == 0 {
			return "No sessions on this host. Start one: terminal op=new cwd=~", false, nil
		}
		now := time.Now().UnixMilli()
		lines := make([]string, 0, len(list))
		for _, sess := range list {
			bits := []string{fmt.Sprintf("%s  %s  %s", sess.Key, sess.Name, sess.Path)}
			if sess.Agent != nil {
				bits = append(bits, sess.Agent.Label)
			}
			if now-sess.Activity < 4000 {
				bits = append(bits, "working")
			} else {
				bits = append(bits, "idle")
			}
			if sess.Attention != nil {
				bits = append(bits, "wants attention")
			}
			if lbl := s.app.Hub().Label(sess.ID); lbl != "" {
				bits = append(bits, fmt.Sprintf("label %q", lbl))
			}
			if devs := len(s.app.Hub().Devices(sess.ID)); devs > 0 {
				bits = append(bits, "open on "+plural(devs, "device"))
			}
			if own != nil && own.ID == sess.ID {
				bits = append(bits, "(this agent)")
			}
			lines = append(lines, strings.Join(bits, " · "))
		}
		return strings.Join(lines, "\n"), false, nil

	case "new":
		created, key, err := s.startAgentSession(ctx, args, "", who)
		if err != nil {
			return "", false, err
		}
		txt := fmt.Sprintf("Started session %s (id %s), an empty shell. To run something in it: terminal op=send session=%s text=\"...\"", created.Name, key, key)
		return s.withFreshStatus(ctx, txt, own, nil, c), true, nil

	case "run":
		if err := s.requireTerminalWriteGrant("terminal op=run", "run"); err != nil {
			return "", false, err
		}
		rawCmd := strArg(args, "cmd")
		if rawCmd == "" {
			return "", false, obs.E(obs.BadRequest, "terminal op=run needs cmd. Example: terminal op=run cwd=~/work name=tests cmd=\"go test ./...\"", nil)
		}
		cmd, ok := agenthub.CleanText(rawCmd, 2000, false)
		if !ok || cmd == "" {
			return "", false, obs.E(obs.BadRequest, "cmd is one line, at most 2000 characters, with no control characters.", nil)
		}
		created, key, err := s.startAgentSession(ctx, args, cmd, who)
		if err != nil {
			return "", false, err
		}
		txt := fmt.Sprintf("Started session %s (id %s) and typed its command. Read it with terminal op=read session=%s.", created.Name, key, key)
		return s.withFreshStatus(ctx, txt, own, nil, c), true, nil

	case "read":
		sess, err := targetSession(args, list, own, ownErr)
		if err != nil {
			return "", false, err
		}
		if own == nil || own.ID != sess.ID {
			if err := s.requireTerminalWriteGrant(fmt.Sprintf("terminal op=read of %s, another session than this agent's own,", sess.Name), "read"); err != nil {
				return "", false, err
			}
		}
		n := 60
		if v, present, ok := intArg(args, "lines"); present {
			if !ok || v < 1 || v > 2000 {
				return "", false, obs.E(obs.BadRequest, "lines is an integer from 1 to 2000.", nil)
			}
			n = v
		}
		raw, err := s.app.Tmux().Run(ctx, []string{"capture-pane", "-p", "-J", "-S", fmt.Sprintf("-%d", n+200), "-t", sess.ID}, tmux.RunOpts{})
		if err != nil {
			return "", false, obs.E(obs.NotFound, "That session no longer exists.", err)
		}
		trimmed := strings.TrimRightFunc(raw, unicode.IsSpace)
		all := strings.Split(trimmed, "\n")
		for i := range all {
			all[i] = strings.TrimRight(all[i], " \t")
		}
		start := 0
		if len(all) > n {
			start = len(all) - n
		}
		slice := all[start:]
		state := "idle"
		if time.Now().UnixMilli()-sess.Activity < 4000 {
			state = "working"
		}
		ag := ""
		if sess.Agent != nil {
			ag = " (" + sess.Agent.Label + ")"
		}
		return fmt.Sprintf("Last %s of %s%s, %s:\n%s", plural(len(slice), "line"), sess.Name, ag, state, strings.Join(slice, "\n")), false, nil

	case "send":
		if err := s.requireTerminalWriteGrant("terminal op=send", "typed"); err != nil {
			return "", false, err
		}
		sessName := strArg(args, "session")
		if sessName == "" {
			return "", false, obs.E(obs.BadRequest, "terminal op=send needs session (an id or name from terminal op=list). Example: terminal op=send session=tests text=\"go test ./...\"", nil)
		}
		sess, err := findSession(sessName, list)
		if err != nil {
			return "", false, err
		}
		if own != nil && own.ID == sess.ID {
			return "", false, obs.E(obs.BadRequest, "That is this agent's own session. To put text in front of the owner there, use device op=draft.", nil)
		}
		rawText := strArg(args, "text")
		text := ""
		if rawText != "" {
			cleaned, ok := agenthub.CleanText(rawText, 4000, false)
			if !ok || cleaned == "" {
				return "", false, obs.E(obs.BadRequest, "text is one line, at most 4000 characters, with no newlines or control characters; enter=true presses Enter after it.", nil)
			}
			text = cleaned
		}
		enter := true
		if v, ok := args["enter"].(bool); ok {
			enter = v
		}
		if text == "" && !enter {
			return "", false, obs.E(obs.BadRequest, "terminal op=send needs text, or enter=true.", nil)
		}
		txt, err := s.sendToSession(ctx, sess, text, enter, who)
		if err != nil {
			return "", false, err
		}
		return s.withFreshStatus(ctx, txt, own, sess, c), true, nil

	case "rename":
		sess, err := targetSession(args, list, own, ownErr)
		if err != nil {
			return "", false, err
		}
		name := strArg(args, "name")
		if !sessions.NameRe.MatchString(name) {
			return "", false, obs.E(obs.BadRequest, "terminal op=rename needs name: letters, digits, _ and -, at most 64. Example: terminal op=rename name=api-server", nil)
		}
		if err := s.app.Sessions().Rename(ctx, sess.ID, name); err != nil {
			return "", false, obs.E(obs.Conflict, err.Error(), err)
		}
		s.app.Hub().Broadcast(sess.ID, "note", map[string]any{}, byMap(who, "renamed this session to "+name))
		s.app.Hub().Note(who, name, fmt.Sprintf("renamed %s to %s", sess.Name, name))
		return s.withFreshStatus(ctx, fmt.Sprintf("Renamed %s to %s.", sess.Name, name), own, sess, c), true, nil

	case "label":
		sess, err := targetSession(args, list, own, ownErr)
		if err != nil {
			return "", false, err
		}
		raw := strArg(args, "text")
		text := ""
		if strings.TrimSpace(raw) != "" {
			cleaned, ok := agenthub.CleanText(raw, 60, false)
			if !ok {
				return "", false, obs.E(obs.BadRequest, "A label is one line of at most 60 characters (empty clears it).", nil)
			}
			text = cleaned
		}
		s.app.Hub().SetLabel(sess.ID, text)
		s.app.RefreshLists()
		act := "cleared the label of " + sess.Name
		msg := sess.Name + "'s label is cleared."
		if text != "" {
			act = "set the label of " + sess.Name
			msg = fmt.Sprintf("%s's row now reads %q under its title.", sess.Name, text)
		}
		s.app.Hub().Note(who, sess.Name, act)
		return s.withFreshStatus(ctx, msg, own, sess, c), true, nil

	case "focus":
		sess, err := targetSession(args, list, own, ownErr)
		if err != nil {
			return "", false, err
		}
		v, err := s.pickDevice(sess.ID, strArg(args, "device"), "host", list)
		if err != nil {
			return "", false, err
		}
		if v == nil {
			return "", false, obs.E(obs.Conflict, "No device is open on this host, so there is no view to switch. Flag the session instead: notify op=attention text=\"...\"", nil)
		}
		if v.SID == sess.ID {
			return fmt.Sprintf("%s is already showing %s.", v.Name, sess.Name), false, nil
		}
		if _, err := s.onDevice(ctx, v, "focus", map[string]any{"host": s.app.Host().ID(), "sid": sess.ID}, byMap(who, "switched to "+sess.Name)); err != nil {
			return "", false, err
		}
		s.app.Hub().Note(who, sess.Name, fmt.Sprintf("switched %s to %s", v.Name, sess.Name))
		return s.withFreshStatus(ctx, fmt.Sprintf("Switched %s to %s.", v.Name, sess.Name), own, sess, c), true, nil

	case "close":
		sessName := strArg(args, "session")
		if sessName == "" {
			return "", false, obs.E(obs.BadRequest, "terminal op=close needs session (an id or name from terminal op=list). Example: terminal op=close session=api-tests", nil)
		}
		sess, err := findSession(sessName, list)
		if err != nil {
			return "", false, err
		}
		if own != nil && own.ID == sess.ID {
			return "", false, obs.E(obs.BadRequest, "An agent cannot close the session it is running in.", nil)
		}
		where := sess
		if own != nil {
			where = own
		}
		if len(s.app.Hub().OpenAsks(where.ID)) >= askOpenMax {
			return "", false, obs.E(obs.Conflict, fmt.Sprintf("There are already %d questions open on %s. Wait for an answer or withdraw one first.", askOpenMax, where.Name), nil)
		}
		targetID, targetName := sess.ID, sess.Name
		a := s.app.Hub().Ask(where.ID, fmt.Sprintf("Close session %s? %s asked to close it.", targetName, who), []string{"Close session", "Keep it"}, "close", byMap(who, "asked to close "+targetName), 0, func(q *agenthub.Ask) {
			if q.Answer == nil || q.Answer.Index != 0 {
				q.Result = fmt.Sprintf("The owner kept %s.", targetName)
				return
			}
			if err := s.app.Sessions().Kill(context.Background(), targetID); err != nil {
				q.Result = fmt.Sprintf("%s had already gone.", targetName)
			} else {
				q.Result = fmt.Sprintf("The owner closed %s.", targetName)
			}
			s.app.Hub().Note(who, targetName, fmt.Sprintf("closed %s (the owner confirmed)", targetName))
		})
		s.app.Attention().FlagAgent(where.ID, fmt.Sprintf("%s asks to close %s", who, targetName))
		s.app.Hub().Note(who, targetName, fmt.Sprintf("asked the owner to close %s", targetName))
		devNote := " (on the next device to open this session; the session is flagged)"
		if v := s.app.Hub().Active(where.ID); v != nil {
			devNote = " on " + v.Name
		}
		msg := fmt.Sprintf("Asked the owner to confirm closing %s%s. It closes only if they tap Close. Question id: %s. Read the outcome: ask op=answer id=%s", targetName, devNote, a.ID, a.ID)
		return s.withFreshStatus(ctx, msg, own, sess, c), true, nil

	default:
		return "", false, obs.E(obs.BadRequest, fmt.Sprintf("terminal has no op %q. Valid ops: list, new, run, send, read, rename, label, focus, close, help.", op), nil)
	}
}

func (s *Server) startAgentSession(ctx context.Context, args map[string]any, cmd, who string) (sessions.Created, string, error) {
	name := strArg(args, "name")
	if name != "" && !sessions.NameRe.MatchString(name) {
		return sessions.Created{}, "", obs.E(obs.BadRequest, "name may only contain letters, digits, _ and -, at most 64.", nil)
	}
	created, err := s.app.Sessions().Create(ctx, sessions.CreateInput{
		Name: name,
		Cwd:  strArg(args, "cwd"),
		Cmd:  cmd,
	})
	if err != nil {
		return sessions.Created{}, "", obs.E(obs.Conflict, err.Error(), err)
	}
	keys, _ := s.app.Sessions().SessionKeys(ctx)
	key := keys[created.ID]
	what := "started session " + created.Name
	if cmd != "" {
		what += " running a command"
	}
	s.app.Hub().Broadcast("", "note", map[string]any{}, byMap(who, what))
	s.app.Hub().Note(who, created.Name, what)
	return created, key, nil
}

func (s *Server) sendToSession(ctx context.Context, sess *sessInfo, text string, enter bool, who string) (string, error) {
	hub := s.app.Hub()
	before := hub.LineOf(sess.ID)
	if why := s.lineClear(ctx, sess.ID, before); why != "" {
		return "", obs.E(obs.Conflict, why, nil)
	}
	if s.atPassword(ctx, sess.ID) {
		return "", obs.E(obs.Conflict, sess.Name+" is at a password prompt; nothing was typed.", nil)
	}
	t0 := time.Now()
	pressed := enter
	if text != "" {
		if hub.LineOf(sess.ID) != before {
			return "", obs.E(obs.Conflict, ownerTyped, nil)
		}
		if _, err := s.app.Tmux().Run(ctx, []string{"send-keys", "-t", sess.ID, "-l", "--", text}, tmux.RunOpts{}); err != nil {
			return "", obs.E(obs.NotFound, "That session no longer exists.", err)
		}
	}
	if text != "" && enter {
		s.settled(ctx, sess.ID)
		if s.typedOutside(ctx, sess.ID, t0.Add(-time.Second)) {
			pressed = false
		}
	}
	if pressed && hub.LineOf(sess.ID) != before {
		if text == "" {
			return "", obs.E(obs.Conflict, ownerTyped, nil)
		}
		pressed = false
	}
	if pressed {
		if _, err := s.app.Tmux().Run(ctx, []string{"send-keys", "-t", sess.ID, "Enter"}, tmux.RunOpts{}); err != nil {
			return "", obs.E(obs.NotFound, "That session no longer exists.", err)
		}
	}
	nChars := len([]rune(text))
	if enter && !pressed {
		hub.SetLine(sess.ID, "owner")
		what := fmt.Sprintf("typed into %s (Enter not pressed: the owner typed meanwhile)", sess.Name)
		hub.Broadcast("", "note", map[string]any{}, byMap(who, what))
		hub.Note(who, sess.Name, fmt.Sprintf("%s (%s)", what, plural(nChars, "character")))
		return fmt.Sprintf("Typed %s into %s, but Enter was NOT pressed: the owner typed there meanwhile, so the line now holds their keys as well. Read it with terminal op=read session=%s.", plural(nChars, "character"), sess.Name, sess.Key), nil
	}
	if pressed {
		hub.SetLine(sess.ID, "clean")
	} else {
		hub.SetLine(sess.ID, "agent")
	}
	suffix := " (no Enter)"
	what := "typed into " + sess.Name
	if enter {
		suffix = " and pressed Enter"
		what += suffix
	}
	hub.Broadcast("", "note", map[string]any{}, byMap(who, what))
	hub.Note(who, sess.Name, fmt.Sprintf("%s (%s)", what, plural(nChars, "character")))
	return fmt.Sprintf("Typed %s into %s%s. Read what it does with terminal op=read session=%s.", plural(nChars, "character"), sess.Name, suffix, sess.Key), nil
}

func (s *Server) withFreshStatus(ctx context.Context, msg string, own, acted *sessInfo, c Caller) string {
	fresh, _ := s.listSessionsWithKeys(ctx)
	var about *sessInfo
	if own != nil {
		for i := range fresh {
			if fresh[i].ID == own.ID {
				about = &fresh[i]
				break
			}
		}
	}
	if about == nil && acted != nil {
		for i := range fresh {
			if fresh[i].ID == acted.ID {
				about = &fresh[i]
				break
			}
		}
	}
	return msg + "\n\n" + s.statusBlock(ctx, about, fresh, own, c)
}
