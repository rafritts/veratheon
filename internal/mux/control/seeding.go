package control

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mux/tmux"
)

func (a *Attachment) seed(target string, prefix []string) {
	a.mu.Lock()
	if a.seeding {
		a.reseedTarget = target
		a.mu.Unlock()
		return
	}
	a.seeding = true
	a.dropping++
	a.mu.Unlock()

	cmds := append([]string{}, prefix...)
	cmds = append(cmds,
		fmt.Sprintf(`display-message -p -t '%s' "%s"`, target, stateFormat()),
		fmt.Sprintf("capture-pane -p -e -J -S -%d -E -1 -t '%s'", initialHistoryLines, target),
		fmt.Sprintf("capture-pane -p -e -q -a -t '%s'", target),
		fmt.Sprintf("capture-pane -p -e -t '%s'", target),
		fmt.Sprintf("capture-pane -p -P -C -t '%s'", target),
	)
	pLen := len(prefix)
	a.command(cmds, func(res []cmdResult) {
		if len(res) < pLen {
			a.finishSeed(nil)
			return
		}
		a.finishSeed(res[pLen:])
	})
}

func (a *Attachment) finishSeed(r []cmdResult) {
	a.mu.Lock()
	a.dropping--
	a.seeding = false
	ok := len(r) >= 5
	for i := 0; ok && i < 5; i++ {
		if !r[i].ok {
			ok = false
		}
	}
	if !ok {
		next := a.reseedTarget
		a.reseedTarget = ""
		retryInitial := a.alive && !a.hasPaneSize
		a.mu.Unlock()
		if next != "" {
			a.seed(next, nil)
		} else if retryInitial {
			a.scheduleReseed()
		}
		return
	}
	st := parseState(r[0].lines)
	w, _ := strconv.Atoi(st["pane_width"])
	h, _ := strconv.Atoi(st["pane_height"])
	if h < 0 {
		h = 0
	}
	a.viewPane = st["pane_id"]
	a.viewWindow = st["window_id"]
	a.inMode = st["pane_in_mode"] != "" && st["pane_in_mode"] != "0"
	a.paneSize = [2]int{w, h}
	a.hasPaneSize = true
	a.lastOwner = a.cfg.Sizes.IsOwner(a.cfg.SID, a.me)
	owner := a.lastOwner
	vp := a.viewPane
	wantStatus := a.statusWanted != a.statusOn
	sw := a.statusWanted
	next := a.reseedTarget
	a.reseedTarget = ""
	paused := a.pausedPanes[vp]
	a.mu.Unlock()

	var buf bytes.Buffer
	buf.WriteString(esc + "c" + esc + "[?2026h")
	histSize, _ := strconv.Atoi(st["history_size"])
	if histSize > 0 && len(r[1].lines) > 0 {
		for i, l := range r[1].lines {
			if i > 0 {
				buf.WriteString("\r\n")
			}
			buf.Write(l)
		}
		buf.WriteString(esc + "[0m" + strings.Repeat("\r\n", h))
	}
	if st["alternate_on"] == "1" {
		paintRows(&buf, r[2].lines, h)
		sy, _ := strconv.Atoi(st["alternate_saved_y"])
		sx, _ := strconv.Atoi(st["alternate_saved_x"])
		fmt.Fprintf(&buf, "%s[%d;%dH%s[?1049h", esc, sy+1, sx+1, esc)
	}
	paintRows(&buf, r[3].lines, h)
	buf.WriteString(modesAndCursor(st) + esc + "[?2026l")
	if len(r[4].lines) > 0 {
		buf.Write(tmux.UnescapeOctal(bytes.Join(r[4].lines, nil)))
	}
	a.tf.Reset()
	a.dropOutput()
	if wantStatus {
		a.setStatus(sw)
	}
	histLoaded := min(histSize, initialHistoryLines)
	a.sendCtl(map[string]any{
		"t":             "seed",
		"cols":          w,
		"rows":          h,
		"pane":          vp,
		"owner":         owner,
		"historyTotal":  histSize,
		"historyLoaded": histLoaded,
	})
	a.tellColours(true)
	a.sendSeedBinary(buf.Bytes())

	if next != "" {
		a.seed(next, nil)
	} else if paused {
		a.continuePane()
	}
}

func (a *Attachment) scheduleReseed() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.alive {
		return
	}
	if a.reseedTimer != nil {
		a.reseedTimer.Stop()
	}
	a.reseedTimer = time.AfterFunc(300*time.Millisecond, func() {
		a.mu.Lock()
		alive, target := a.alive, a.viewPane
		if target == "" {
			target = a.cfg.SID
		}
		a.mu.Unlock()
		if alive && target != "" {
			a.seed(target, nil)
		}
	})
}

func (a *Attachment) continuePane() {
	a.mu.Lock()
	vp := a.viewPane
	if vp == "" || a.seeding {
		a.mu.Unlock()
		return
	}
	delete(a.pausedPanes, vp)
	a.mu.Unlock()
	a.seed(vp, []string{fmt.Sprintf("refresh-client -A '%s:continue'", vp)})
}

func (a *Attachment) tellColours(force bool) {
	if !a.cfg.Tmux.PaneColours {
		return
	}
	a.mu.Lock()
	c, vp := a.colours, a.viewPane
	a.mu.Unlock()
	if c == nil || vp == "" {
		return
	}
	key := c[0] + "/" + c[1]
	toldMu.Lock()
	if !force && toldColours[vp] == key {
		toldMu.Unlock()
		return
	}
	if len(toldColours) > 2000 {
		toldColours = map[string]string{}
	}
	toldColours[vp] = key
	toldMu.Unlock()
	a.command([]string{
		fmt.Sprintf("refresh-client -r '%s:%s]10;%s\x07'", vp, esc, XColour(c[0])),
		fmt.Sprintf("refresh-client -r '%s:%s]11;%s\x07'", vp, esc, XColour(c[1])),
	}, nil)
}

func (a *Attachment) reportOwner() {
	a.mu.Lock()
	o := a.cfg.Sizes.IsOwner(a.cfg.SID, a.me)
	changed := o != a.lastOwner && a.hasPaneSize
	sz := a.paneSize
	if changed {
		a.lastOwner = o
	}
	a.mu.Unlock()
	if changed {
		a.sendCtl(map[string]any{"t": "size", "cols": sz[0], "rows": sz[1], "owner": o})
	}
}

func (a *Attachment) imposeSize() {
	a.mu.Lock()
	sz := a.lastClientSize
	a.mu.Unlock()
	w, h, ok := strings.Cut(sz, "x")
	if !ok {
		return
	}
	go func() {
		res := <-a.command([]string{
			fmt.Sprintf("resize-window -t '%s' -x %s -y %s", a.cfg.SID, w, h),
			fmt.Sprintf("display-message -p -t '%s' '#{window_id}'", a.cfg.SID),
		}, nil)
		if len(res) >= 2 && res[0].ok && res[1].ok && len(res[1].lines) > 0 {
			a.cfg.Sizes.RecordWindow(a.cfg.SID, strings.TrimSpace(string(res[1].lines[0])))
		}
	}()
}

func (a *Attachment) claimSize() {
	if !a.me.Follow {
		return
	}
	a.cfg.Sizes.Touch(a.me)
	if a.cfg.Sizes.IsOwner(a.cfg.SID, a.me) {
		a.imposeSize()
	} else {
		a.cfg.Sizes.SetOwner(a.cfg.SID, a.me)
	}
}

func (a *Attachment) softClaimSize() {
	if !a.me.Follow || a.cfg.Sizes.IsOwner(a.cfg.SID, a.me) {
		return
	}
	if !a.cfg.Sizes.BusyOther(a.cfg.SID, a.me) {
		a.cfg.Sizes.SetOwner(a.cfg.SID, a.me)
	} else {
		a.reportOwner()
	}
}

func (a *Attachment) claimForInput() {
	a.tellColours(false)
	if !a.me.Follow {
		return
	}
	if a.cfg.Sizes.IsOwner(a.cfg.SID, a.me) {
		a.cfg.Sizes.Touch(a.me)
	} else {
		a.claimSize()
	}
}
