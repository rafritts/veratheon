package unified

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/rafritts/veratheon/internal/mux/agenthub"
	"github.com/rafritts/veratheon/internal/obs"
)

const (
	keyTextMax = 12
	deviceHelp = `device — control owner device settings, autocorrect mode, prompt drafts, and phone key bar buttons.
Ops:
  settings — inspect or change device settings (action=list|get|set, key?, value?, device?)
  mode     — set autocorrect for this session (value=on|off|auto, session?, device?)
  draft    — type a one-line draft without Enter on your own session's cursor (text, device?) [requires write Grant on terminal/*]
  keys     — add up to 4 quick-tap buttons to your own session's phone key bar (keys=[{"label":"yes","send":"y+Enter"}])
  clear    — remove extra keys from your own session's phone key bar`
)

var (
	keyNames = map[string]bool{
		"Enter": true, "Escape": true, "Tab": true, "Up": true,
		"Down": true, "Left": true, "Right": true, "Backspace": true,
	}
	ctrlKeyRe = regexp.MustCompile(`^C-[a-z]$`)
)

// KeyTextShowable reports whether text can be rendered completely on a key bar button.
func KeyTextShowable(text string) bool {
	if text == "" || len([]rune(text)) > keyTextMax || strings.TrimSpace(text) != text {
		return false
	}
	for _, r := range text {
		if unicode.Is(unicode.C, r) || unicode.Is(unicode.M, r) {
			return false
		}
		if unicode.Is(unicode.Z, r) && r != ' ' {
			return false
		}
	}
	return true
}

// ParseKeySend parses a key spec ("Enter", "C-c", "yes", "y+Enter") into (text, key, ok).
func ParseKeySend(s string) (string, string, bool) {
	if s == "" {
		return "", "", false
	}
	isKey := func(k string) bool { return keyNames[k] || ctrlKeyRe.MatchString(k) }
	if isKey(s) {
		return "", s, true
	}
	text, key := s, ""
	if i := strings.LastIndexByte(s, '+'); i > 0 && isKey(s[i+1:]) {
		text, key = s[:i], s[i+1:]
	}
	if !KeyTextShowable(text) {
		return "", "", false
	}
	return text, key, true
}

func (s *Server) handleDevice(ctx context.Context, c Caller, op string, args map[string]any) (string, bool, error) {
	if op == "help" || op == "" {
		return deviceHelp, false, nil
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
	case "settings":
		return s.handleDeviceSettingsOp(ctx, c, args, own, who, list)

	case "keys", "clear":
		sess, err := targetSession(args, list, own, ownErr)
		if err != nil {
			return "", false, err
		}
		if own == nil || own.ID != sess.ID {
			if own != nil {
				return "", false, obs.E(obs.BadRequest, fmt.Sprintf("device op=%s is for this agent's own session (%s) only.", op, own.Name), nil)
			}
			return "", false, obs.E(obs.BadRequest, fmt.Sprintf("device op=%s is for the session this agent runs in, and this agent is not in an identified session.", op), nil)
		}
		if !own.Verified {
			if err := s.requireTerminalWriteGrant(fmt.Sprintf("device op=%s without a verified session token", op), "changed"); err != nil {
				return "", false, err
			}
		}
		if op == "clear" {
			s.app.Hub().SetKeys(sess.ID, nil)
			s.app.Hub().Broadcast(sess.ID, "note", map[string]any{}, byMap(who, "removed its keys from the key bar"))
			s.app.Hub().Note(who, sess.Name, "removed its keys from the key bar")
			return s.withFreshStatus(ctx, "The extra keys are gone from the key bar.", own, sess, c), true, nil
		}
		rawList, ok := args["keys"].([]any)
		if !ok {
			return "", false, obs.E(obs.BadRequest, `device op=keys needs keys, a list of { label, send }. Example: device op=keys keys=[{"label":"yes","send":"y+Enter"}]`, nil)
		}
		if len(rawList) == 0 {
			s.app.Hub().SetKeys(sess.ID, nil)
			s.app.Hub().Broadcast(sess.ID, "note", map[string]any{}, byMap(who, "removed its keys from the key bar"))
			s.app.Hub().Note(who, sess.Name, "removed its keys from the key bar")
			return s.withFreshStatus(ctx, "The extra keys are gone from the key bar.", own, sess, c), true, nil
		}
		if len(rawList) > 4 {
			return "", false, obs.E(obs.BadRequest, "At most 4 extra keys.", nil)
		}
		specs := make([]agenthub.KeySpec, 0, len(rawList))
		labels := make([]string, 0, len(rawList))
		for i, item := range rawList {
			km, _ := item.(map[string]any)
			lbl, ok := agenthub.CleanText(strArg(km, "label"), 12, false)
			if !ok || lbl == "" {
				return "", false, obs.E(obs.BadRequest, fmt.Sprintf("Key %d: label is one line of at most 12 characters.", i+1), nil)
			}
			txt, key, ok := ParseKeySend(strArg(km, "send"))
			if !ok {
				return "", false, obs.E(obs.BadRequest, fmt.Sprintf("Key %d: send is text (at most %d visible characters, no leading/trailing space), a key name, or text+Key (\"y+Enter\"). Key names: Enter, Escape, Tab, Up, Down, Left, Right, Backspace, C-a..C-z.", i+1, keyTextMax), nil)
			}
			specs = append(specs, agenthub.KeySpec{Label: lbl, Text: txt, Key: key})
			labels = append(labels, lbl)
		}
		s.app.Hub().SetKeys(sess.ID, specs)
		what := fmt.Sprintf("added %s to the key bar: %s", plural(len(specs), "key"), strings.Join(labels, ", "))
		s.app.Hub().Broadcast(sess.ID, "note", map[string]any{}, byMap(who, what))
		s.app.Hub().Note(who, sess.Name, what)
		msg := strings.ToUpper(what[:1]) + what[1:] + ". They stay until device op=clear or the session ends; the key bar shows on touch devices."
		return s.withFreshStatus(ctx, msg, own, sess, c), true, nil

	case "mode":
		sess, err := targetSession(args, list, own, ownErr)
		if err != nil {
			return "", false, err
		}
		v, err := s.pickDevice(sess.ID, strArg(args, "device"), "session", list)
		if err != nil {
			return "", false, err
		}
		if v == nil {
			return "", false, obs.E(obs.Conflict, "No device has this session open. Input happens on a device, so one must be viewing the session.", nil)
		}
		val := strArg(args, "value")
		if val != "on" && val != "off" && val != "auto" {
			return "", false, obs.E(obs.BadRequest, "device op=mode needs value=on, value=off, or value=auto.", nil)
		}
		what := "turned autocorrect " + val
		if val == "auto" {
			what = "set autocorrect to follow the setting"
		}
		res, err := s.onDevice(ctx, v, "input-mode", map[string]any{"value": val}, byMap(who, what))
		if err != nil {
			return "", false, err
		}
		s.app.Hub().Note(who, sess.Name, fmt.Sprintf("%s on %s", what, v.Name))
		on := val == "on"
		if val == "auto" {
			if rm, ok := res.(map[string]any); ok {
				on = rm["mode"] == "inline"
			}
		}
		how := "keys go straight to the terminal"
		if on {
			how = "typing goes in at the terminal cursor, with corrections"
		}
		var msg string
		if val == "auto" {
			st := "off"
			if on {
				st = "on"
			}
			msg = fmt.Sprintf("Autocorrect follows the setting again for this session on %s, and is %s: %s.", v.Name, st, how)
		} else {
			msg = fmt.Sprintf("Autocorrect is %s for this session on %s: %s. Other sessions keep their own.", val, v.Name, how)
		}
		return s.withFreshStatus(ctx, msg, own, sess, c), true, nil

	case "draft":
		if err := s.requireTerminalWriteGrant("device op=draft", "typed"); err != nil {
			return "", false, err
		}
		sess, err := targetSession(args, list, own, ownErr)
		if err != nil {
			return "", false, err
		}
		if own == nil || own.ID != sess.ID {
			if own != nil {
				return "", false, obs.E(obs.BadRequest, fmt.Sprintf("device op=draft is for this agent's own session (%s) only. To type into another session: terminal op=send.", own.Name), nil)
			}
			return "", false, obs.E(obs.BadRequest, "device op=draft is for the session this agent runs in, and this agent is not in an identified session.", nil)
		}
		v, err := s.pickDevice(sess.ID, strArg(args, "device"), "session", list)
		if err != nil {
			return "", false, err
		}
		if v == nil {
			return "", false, obs.E(obs.Conflict, "No device has this session open. Input happens on a device, so one must be viewing the session.", nil)
		}
		rawText := strArg(args, "text")
		if rawText == "" {
			return "", false, obs.E(obs.BadRequest, `device op=draft needs text. Example: device op=draft text="git push origin main"`, nil)
		}
		text, ok := agenthub.CleanText(rawText, 2000, false)
		if !ok || text == "" {
			return "", false, obs.E(obs.BadRequest, "A draft is one line of text, at most 2000 characters, with no newlines, tabs, or control characters.", nil)
		}
		hub := s.app.Hub()
		before := hub.LineOf(sess.ID)
		if why := s.lineClear(ctx, sess.ID, before); why != "" {
			return "", false, obs.E(obs.Conflict, why, nil)
		}
		if s.atPassword(ctx, sess.ID) {
			return "", false, obs.E(obs.Conflict, "The session is at a password prompt; nothing was typed.", nil)
		}
		if hub.LineOf(sess.ID) != before {
			return "", false, obs.E(obs.Conflict, ownerTyped, nil)
		}
		finish := hub.ExpectDraft(sess.ID, before)
		_, cmdErr := s.onDevice(ctx, v, "draft", map[string]any{"text": text}, byMap(who, "typed a draft at the cursor"))
		dropped := finish()
		if cmdErr != nil {
			return "", false, cmdErr
		}
		if dropped {
			return "", false, obs.E(obs.Conflict, ownerTyped, nil)
		}
		hub.SetLine(sess.ID, "agent")
		nChars := len([]rune(text))
		hub.Note(who, sess.Name, fmt.Sprintf("typed a draft (%s) on %s", plural(nChars, "character"), v.Name))
		msg := fmt.Sprintf("Typed a draft of %s at the cursor on %s, without Enter. The owner reads, changes, and sends it.", plural(nChars, "character"), v.Name)
		return s.withFreshStatus(ctx, msg, own, sess, c), true, nil

	default:
		return "", false, obs.E(obs.BadRequest, fmt.Sprintf("device has no op %q. Valid ops: settings, mode, draft, keys, clear, help.", op), nil)
	}
}

func (s *Server) handleDeviceSettingsOp(ctx context.Context, c Caller, args map[string]any, own *sessInfo, who string, list []sessInfo) (string, bool, error) {
	action := strArg(args, "action")
	if action == "" {
		action = "list"
	}
	if action != "list" && action != "get" && action != "set" {
		return "", false, obs.E(obs.BadRequest, "device op=settings takes action=list, get, or set.", nil)
	}
	key := trunc(strArg(args, "key"), 40)
	if (action == "get" || action == "set") && key == "" {
		return "", false, obs.E(obs.BadRequest, fmt.Sprintf("device op=settings action=%s needs key (device op=settings action=list shows every key).", action), nil)
	}
	val, hasVal := args["value"]
	if action == "set" && !hasVal {
		return "", false, obs.E(obs.BadRequest, fmt.Sprintf("device op=settings action=set needs value. Example: device op=settings action=set key=%s value=...", key), nil)
	}
	devArg := strArg(args, "device")
	all := strings.EqualFold(devArg, "all")
	if all && action != "set" {
		return "", false, obs.E(obs.BadRequest, "device=all is for action=set only.", nil)
	}
	var targets []*agenthub.View
	if all {
		targets = s.app.Hub().Devices("")
	} else {
		sid := ""
		if own != nil {
			sid = own.ID
		}
		v, err := s.pickDevice(sid, devArg, "host", list)
		if err != nil {
			return "", false, err
		}
		if v != nil {
			targets = []*agenthub.View{v}
		}
	}
	if len(targets) == 0 {
		return "", false, obs.E(obs.Conflict, "No device is open on this host. Settings live on each device, so one must be open.", nil)
	}
	if action == "list" || action == "get" {
		v := targets[0]
		res, err := s.onDevice(ctx, v, "setting", map[string]any{"op": action, "key": key}, nil)
		if err != nil {
			return "", false, err
		}
		fmtItem := func(m map[string]any) string {
			jb, _ := json.Marshal(m["value"])
			line := fmt.Sprintf("%s = %s  %s\n    %s", strArg(m, "key"), string(jb), strArg(m, "allowed"), strArg(m, "label"))
			if hint := strArg(m, "hint"); hint != "" {
				line += ": " + hint
			}
			return line
		}
		if action == "get" {
			if m, ok := res.(map[string]any); ok {
				return fmt.Sprintf("On %s: %s", v.Name, fmtItem(m)), false, nil
			}
			b, _ := json.Marshal(res)
			return fmt.Sprintf("On %s: %s", v.Name, string(b)), false, nil
		}
		var out []string
		if arr, ok := res.([]any); ok {
			for _, item := range arr {
				if m, ok := item.(map[string]any); ok {
					out = append(out, fmtItem(m))
				}
			}
		}
		return fmt.Sprintf("Settings on %s:\n%s", v.Name, strings.Join(out, "\n")), false, nil
	}

	ownName := ""
	if own != nil {
		ownName = own.Name
	}
	var lines []string
	for _, v := range targets {
		res, err := s.onDevice(ctx, v, "setting", map[string]any{"op": "set", "key": key, "value": val}, byMap(who, "set "+key))
		if err != nil {
			return "", false, err
		}
		m, _ := res.(map[string]any)
		jb, _ := json.Marshal(m["value"])
		lines = append(lines, fmt.Sprintf("%s: %s is now %s.", v.Name, strArg(m, "label"), string(jb)))
		s.app.Hub().Note(who, ownName, fmt.Sprintf("set %s to %s on %s", key, string(jb), v.Name))
	}
	return s.withFreshStatus(ctx, strings.Join(lines, "\n"), own, own, c), true, nil
}
