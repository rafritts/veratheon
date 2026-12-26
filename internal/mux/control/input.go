package control

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mux/input"
	"github.com/rafritts/veratheon/internal/mux/tmux"
	"github.com/rafritts/veratheon/internal/mux/tty"
)

// HandleMessage processes an incoming browser WebSocket frame.
func (a *Attachment) HandleMessage(raw []byte, isBinary bool) {
	a.mu.Lock()
	if !a.alive {
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	if isBinary {
		if a.cfg.OnInput != nil {
			a.cfg.OnInput(InputEvent{Kind: "bytes"})
		}
		a.claimForInput()
		cp := append([]byte(nil), raw...)
		a.enqueue(func() { a.leaveMode(); a.writeBytes(cp) })
		return
	}
	var msg struct {
		T     string  `json:"t"`
		D     string  `json:"d"`
		A     any     `json:"a"`
		Text  string  `json:"text"`
		Enter bool    `json:"enter"`
		Soft  bool    `json:"soft"`
		Cols  float64 `json:"cols"`
		Rows  float64 `json:"rows"`
		FG    string  `json:"fg"`
		BG    string  `json:"bg"`
		On    bool    `json:"on"`
		N     float64 `json:"n"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}
	switch msg.T {
	case "in":
		if msg.D == "" {
			return
		}
		if msg.A != nil && msg.A != false && msg.A != float64(0) {
			if a.cfg.OnInput == nil || a.cfg.OnInput(InputEvent{Kind: "in", Text: msg.D, Agent: true}) {
				a.enqueue(func() { a.leaveMode(); a.writeText(msg.D) })
			}
			return
		}
		if a.cfg.OnInput != nil {
			a.cfg.OnInput(InputEvent{Kind: "in", Text: msg.D})
		}
		a.claimForInput()
		a.enqueue(func() { a.leaveMode(); a.writeText(msg.D) })
	case "send":
		if a.cfg.OnInput != nil {
			a.cfg.OnInput(InputEvent{Kind: "send", Text: msg.Text, Enter: msg.Enter})
		}
		a.claimForInput()
		a.enqueue(func() { a.doSend(msg.Text, msg.Enter) })
	case "claim":
		if msg.Soft {
			a.softClaimSize()
		} else {
			a.claimSize()
		}
	case "resize":
		c, r := int(msg.Cols), int(msg.Rows)
		if c < 2 || c > 500 || r < 2 || r > 300 {
			return
		}
		key := fmt.Sprintf("%dx%d", c, r)
		a.mu.Lock()
		changed := key != a.lastClientSize
		a.lastClientSize = key
		a.mu.Unlock()
		if changed && a.cfg.Sizes.IsOwner(a.cfg.SID, a.me) {
			a.imposeSize()
		}
	case "colours":
		if !hexColRe.MatchString(msg.FG) || !hexColRe.MatchString(msg.BG) {
			return
		}
		a.mu.Lock()
		a.colours = &[2]string{strings.ToLower(msg.FG), strings.ToLower(msg.BG)}
		a.mu.Unlock()
		a.tellColours(true)
	case "status":
		a.setStatus(msg.On)
	case "tty":
		n := int(msg.N)
		a.enqueue(func() { a.readTTY(n) })
	}
}

func (a *Attachment) leaveMode() {
	a.mu.Lock()
	if !a.inMode || a.viewPane == "" {
		a.mu.Unlock()
		return
	}
	a.inMode = false
	vp := a.viewPane
	a.mu.Unlock()
	a.command([]string{fmt.Sprintf("copy-mode -q -t '%s'", vp)}, nil)
}

func (a *Attachment) sendKeysPrefix() string {
	if a.me.Follow && a.cfg.Tmux.SendKeysK {
		return "-K "
	}
	return ""
}

func (a *Attachment) sendHex(buf []byte) {
	a.sendHexTo("", buf)
}

func (a *Attachment) sendHexTo(target string, buf []byte) {
	if len(buf) == 0 {
		return
	}
	parts := make([]string, len(buf))
	for i, b := range buf {
		parts[i] = fmt.Sprintf("%02x", b)
	}
	tflag := ""
	if target != "" {
		tflag = "-t " + target + " "
	}
	a.command([]string{fmt.Sprintf("send-keys %s%s-H %s", a.sendKeysPrefix(), tflag, strings.Join(parts, " "))}, nil)
}

func (a *Attachment) writeBytes(buf []byte) {
	for _, ch := range input.ByteChunks(buf, 1024) {
		a.sendHex(ch)
	}
}

func (a *Attachment) writeText(text string) {
	a.writeTextTo("", text)
}

func (a *Attachment) writeTextTo(target, text string) {
	k := a.sendKeysPrefix()
	tflag := ""
	if target != "" {
		tflag = "-t " + target + " "
	}
	for _, p := range input.PlanText(text, 1024, 1000) {
		if len(p.Hex) > 0 {
			a.sendHexTo(target, p.Hex)
			continue
		}
		escaped := strings.ReplaceAll(p.Text, `'`, `'"'"'`)
		a.command([]string{fmt.Sprintf("send-keys %s%s-l -- '%s'", k, tflag, escaped)}, nil)
	}
}

func (a *Attachment) sleepCtx(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-a.ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (a *Attachment) doSend(text string, enter bool) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	a.mu.Lock()
	vp := a.viewPane
	a.mu.Unlock()
	if vp == "" {
		return
	}
	a.leaveMode()
	if text == "" {
		if enter {
			a.command([]string{fmt.Sprintf("send-keys -t %s Enter", vp)}, nil)
		}
		return
	}
	if !strings.Contains(text, "\n") {
		a.writeTextTo(vp, text)
		if enter {
			if !a.sleepCtx(30 * time.Millisecond) {
				return
			}
			a.command([]string{fmt.Sprintf("send-keys -t %s Enter", vp)}, nil)
		}
		return
	}
	rb := make([]byte, 6)
	_, _ = rand.Read(rb)
	bufName := "veratheon-" + hex.EncodeToString(rb)
	if _, err := a.cfg.Tmux.Run(a.ctx, []string{"load-buffer", "-b", bufName, "-"}, tmux.RunOpts{Input: text}); err != nil {
		return
	}
	res := <-a.command([]string{fmt.Sprintf("paste-buffer -p -d -b %s -t %s", bufName, vp)}, nil)
	if len(res) == 0 || !res[0].ok {
		a.command([]string{fmt.Sprintf("delete-buffer -b %s", bufName)}, nil)
		return
	}
	if enter {
		if !a.sleepCtx(50 * time.Millisecond) {
			return
		}
		a.command([]string{fmt.Sprintf("send-keys -t %s Enter", vp)}, nil)
	}
}

func (a *Attachment) readTTY(n int) {
	a.mu.Lock()
	target := a.viewPane
	if target == "" {
		target = a.cfg.SID
	}
	a.mu.Unlock()
	res := <-a.command([]string{fmt.Sprintf("display-message -p -t '%s' '#{pane_tty} #{pane_current_command}'", target)}, nil)
	line := ""
	if len(res) > 0 && res[0].ok && len(res[0].lines) > 0 {
		line = string(res[0].lines[0])
	}
	dev, cmd, _ := strings.Cut(line, " ")
	if modes, ok := tty.Read(a.ctx, dev); ok {
		a.sendCtl(map[string]any{"t": "tty", "n": n, "canon": modes.Canon, "echo": modes.Echo, "erase": modes.Erase, "utf8": modes.UTF8, "cmd": cmd})
	} else {
		a.sendCtl(map[string]any{"t": "tty", "n": n, "unknown": true})
	}
}

var statusFormats = map[string]string{
	"on":    "#{status}",
	"style": "#{E:status-style}",
	"line":  "#{T:status-format[0]}",
}

const statusSub = "veratheon-status-"

func (a *Attachment) setStatus(on bool) {
	a.mu.Lock()
	a.statusWanted = on
	if on == a.statusOn || !a.alive || a.viewPane == "" {
		a.mu.Unlock()
		return
	}
	a.statusOn = on
	if on {
		a.statusVals = nil
		a.statusSent = ""
	}
	a.mu.Unlock()
	if on {
		var cmds []string
		for k, f := range statusFormats {
			cmds = append(cmds, fmt.Sprintf("refresh-client -B '%s%s::%s'", statusSub, k, f))
		}
		a.command(cmds, nil)
		a.readStatus()
	} else {
		var cmds []string
		for k := range statusFormats {
			cmds = append(cmds, fmt.Sprintf("refresh-client -B '%s%s'", statusSub, k))
		}
		a.command(cmds, nil)
	}
}

func (a *Attachment) readStatus() {
	keys := []string{"on", "style", "line"}
	cmds := make([]string, len(keys))
	for i, k := range keys {
		cmds[i] = fmt.Sprintf("display-message -p '%s'", statusFormats[k])
	}
	go func() {
		rs := <-a.command(cmds, nil)
		a.mu.Lock()
		if !a.statusOn || len(rs) != len(keys) {
			a.mu.Unlock()
			return
		}
		vals := map[string]string{}
		for i, k := range keys {
			if !rs[i].ok {
				a.mu.Unlock()
				return
			}
			vals[k] = string(bytes.Join(rs[i].lines, nil))
		}
		a.statusVals = vals
		a.mu.Unlock()
		a.pushStatus()
	}()
}

func (a *Attachment) onSubscription(s string) {
	parts := strings.SplitN(s, " ", 3)
	if len(parts) < 2 || !strings.HasPrefix(parts[1], statusSub) {
		return
	}
	key := strings.TrimPrefix(parts[1], statusSub)
	if _, ok := statusFormats[key]; !ok {
		return
	}
	_, val, ok := strings.Cut(s, " : ")
	if !ok {
		return
	}
	a.mu.Lock()
	if !a.statusOn {
		a.mu.Unlock()
		return
	}
	if a.statusVals == nil {
		a.mu.Unlock()
		a.readStatus()
		return
	}
	a.statusVals[key] = val
	a.mu.Unlock()
	a.pushStatus()
}

func (a *Attachment) pushStatus() {
	a.mu.Lock()
	if !a.statusOn || a.statusVals == nil {
		a.mu.Unlock()
		return
	}
	msg := map[string]any{"t": "status", "enabled": a.statusVals["on"] != "off", "style": a.statusVals["style"], "line": a.statusVals["line"]}
	raw, _ := json.Marshal(msg)
	if string(raw) == a.statusSent {
		a.mu.Unlock()
		return
	}
	a.statusSent = string(raw)
	a.mu.Unlock()
	_ = a.ws.SendText(raw)
}

// End shuts down the control client and closes the browser WebSocket.
func (a *Attachment) End(reason string) {
	a.mu.Lock()
	if !a.alive {
		a.mu.Unlock()
		return
	}
	a.alive = false
	if a.reseedTimer != nil {
		a.reseedTimer.Stop()
	}
	groups := a.groups
	a.groups = nil
	a.mu.Unlock()

	a.tf.Reset()
	a.cancel()
	a.closeOutput()
	a.cfg.Sizes.Leave(a.cfg.SID, a.me)
	for _, g := range groups {
		g.done <- nil
	}
	a.proc.Close()
	if reason == "" {
		if a.cfg.HasSession != nil && a.cfg.HasSession(context.Background(), a.cfg.SID) {
			reason = "detached"
		} else {
			reason = "ended"
		}
	}
	a.mu.Lock()
	a.exitReason = reason
	a.mu.Unlock()
	a.sendCtl(map[string]any{"t": "exit", "reason": reason})
	code := 4000
	if reason == "detached" {
		code = 4001
	}
	_ = a.ws.Close(code, reason)
}
