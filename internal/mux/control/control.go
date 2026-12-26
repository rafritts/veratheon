package control

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/mux/tmux"
)

const (
	initialHistoryLines = 150
	pauseAfterS         = 3
	outCoalesceWindow   = 6 * time.Millisecond
	outCoalesceMaxBytes = 16 * 1024
)

var (
	blockEndRe = regexp.MustCompile(`^%(end|error) \d+ (\d+) (\d+)$`)
	hexColRe   = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// Socket is the minimal WebSocket seam control needs (allows unit testing).
type Socket interface {
	SendText(data []byte) error
	SendBinary(data []byte) error
	Close(code int, reason string) error
}

// InputEvent describes user or agent input sent from a browser socket.
type InputEvent struct {
	Kind  string // "in", "send", "bytes"
	Text  string
	Enter bool
	Agent bool
}

// AttachConfig configures one browser control-mode attachment.
type AttachConfig struct {
	Tmux       *tmux.Client
	Sizes      *SizeCoordinator
	SID        string
	Cols       int
	Rows       int
	Sizing     string // "follow" or "never"
	Claim      string // "soft" or "hard"
	HasSession func(ctx context.Context, sid string) bool
	OnInput    func(InputEvent) bool
	OnPID      func(pid int, added bool)
}

type cmdResult struct {
	ok    bool
	lines [][]byte
}

type cmdGroup struct {
	n       int
	results []cmdResult
	syncFn  func([]cmdResult)
	done    chan []cmdResult
}

// Attachment manages one live `tmux -C` process bridged to a browser Socket.
type Attachment struct {
	cfg    AttachConfig
	ws     Socket
	proc   *tmux.ControlProcess
	me     *SizeClient
	tf     *TitleFilter
	ctx    context.Context
	cancel context.CancelFunc

	mu             sync.Mutex
	cmdMu          sync.Mutex
	alive          bool
	exitReason     string
	viewPane       string
	viewWindow     string
	paneSize       [2]int
	hasPaneSize    bool
	dropping       int
	seeding        bool
	reseedTarget   string
	pausedPanes    map[string]bool
	lastClientSize string
	lastOwner      bool
	inMode         bool
	colours        *[2]string
	groups         []*cmdGroup
	statusWanted   bool
	statusOn       bool
	statusVals     map[string]string
	statusSent     string
	reseedTimer    *time.Timer
	inCh           chan func()

	outMu     sync.Mutex
	outClosed bool
	outBuf    []byte
	outTimer  *time.Timer
}

var (
	toldMu      sync.Mutex
	toldColours = map[string]string{}
)

// Attach starts a tmux control-mode client for cfg.SID and begins streaming.
func Attach(ctx context.Context, ws Socket, cfg AttachConfig) (*Attachment, error) {
	proc, err := cfg.Tmux.ControlClient([]string{"attach-session", "-f", fmt.Sprintf("pause-after=%d", pauseAfterS), "-t", cfg.SID})
	if err != nil {
		return nil, err
	}
	actx, cancel := context.WithCancel(ctx)
	a := &Attachment{
		cfg:            cfg,
		ws:             ws,
		proc:           proc,
		ctx:            actx,
		cancel:         cancel,
		alive:          true,
		pausedPanes:    map[string]bool{},
		lastClientSize: fmt.Sprintf("%dx%d", cfg.Cols, cfg.Rows),
		inCh:           make(chan func(), 256),
	}
	a.tf = NewTitleFilter(func(h []byte) {
		a.mu.Lock()
		alive := a.alive
		a.mu.Unlock()
		if alive {
			a.queueOutput(h)
		}
	})
	a.me = &SizeClient{
		Follow:       cfg.Sizing != "never",
		ReportOwner:  a.reportOwner,
		ResizeWindow: a.imposeSize,
	}
	if cfg.OnPID != nil && proc.PID() > 0 {
		cfg.OnPID(proc.PID(), true)
	}
	cfg.Sizes.Join(cfg.SID, a.me)

	go a.inputLoop()
	go a.readLoop()

	a.sendCtl(map[string]any{"t": "hello", "id": cfg.SID})
	if a.me.Follow && cfg.Claim == "hard" {
		a.claimSize()
	} else if a.me.Follow {
		a.softClaimSize()
	}
	a.seed(cfg.SID, nil)
	return a, nil
}

func (a *Attachment) inputLoop() {
	for {
		select {
		case <-a.ctx.Done():
			return
		case fn := <-a.inCh:
			if fn != nil {
				fn()
			}
		}
	}
}

func (a *Attachment) enqueue(fn func()) {
	select {
	case a.inCh <- fn:
	case <-a.ctx.Done():
	}
}

func (a *Attachment) sendCtl(v any) {
	b, err := json.Marshal(v)
	if err == nil {
		_ = a.ws.SendText(b)
	}
}

func (a *Attachment) command(cmds []string, syncFn func([]cmdResult)) <-chan []cmdResult {
	ch := make(chan []cmdResult, 1)
	a.cmdMu.Lock()
	a.mu.Lock()
	if !a.alive {
		a.mu.Unlock()
		a.cmdMu.Unlock()
		empty := make([]cmdResult, len(cmds))
		if syncFn != nil {
			syncFn(empty)
		}
		ch <- empty
		return ch
	}
	g := &cmdGroup{n: len(cmds), syncFn: syncFn, done: ch}
	a.groups = append(a.groups, g)
	a.mu.Unlock()
	err := a.proc.WriteLine(strings.Join(cmds, " ; "))
	a.cmdMu.Unlock()
	if err != nil {
		a.End("closed")
	}
	return ch
}

func (a *Attachment) finishBlock(ok bool, lines [][]byte) {
	a.mu.Lock()
	if len(a.groups) == 0 {
		a.mu.Unlock()
		return
	}
	g := a.groups[0]
	g.results = append(g.results, cmdResult{ok: ok, lines: lines})
	done := !ok || len(g.results) == g.n
	if done {
		a.groups = a.groups[1:]
	}
	a.mu.Unlock()
	if done {
		if g.syncFn != nil {
			g.syncFn(g.results)
		}
		g.done <- g.results
	}
}

func (a *Attachment) readLoop() {
	defer func() {
		_ = a.proc.Cmd.Wait()
		if a.cfg.OnPID != nil && a.proc.PID() > 0 {
			a.cfg.OnPID(a.proc.PID(), false)
		}
		a.End("")
	}()
	reader := bufio.NewReaderSize(a.proc.Stdout, 64*1024)
	type blockState struct {
		num   string
		flags string
		lines [][]byte
	}
	var blk *blockState
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			if line[len(line)-1] == '\n' {
				line = line[:len(line)-1]
			}
			if blk != nil {
				if len(line) > 0 && line[0] == '%' {
					if m := blockEndRe.FindSubmatch(line); len(m) == 4 && string(m[2]) == blk.num {
						b := blk
						blk = nil
						if b.flags == "1" {
							a.finishBlock(string(m[1]) == "end", b.lines)
						}
						continue
					}
				}
				cp := append([]byte(nil), line...)
				blk.lines = append(blk.lines, cp)
				continue
			}
			if len(line) > 0 && line[0] == '%' {
				if out, ok := tmux.ParseOutput(line); ok {
					a.onOutput(out.Pane, out.Data)
					continue
				}
				s := string(line)
				parts := strings.Split(s, " ")
				kind := parts[0]
				if kind == "%begin" && len(parts) >= 4 {
					blk = &blockState{num: parts[2], flags: parts[3]}
					continue
				}
				a.handleEvent(kind, parts, s)
			}
		}
		if err != nil {
			return
		}
	}
}

func (a *Attachment) handleEvent(kind string, parts []string, full string) {
	arg := func(i int) string {
		if i < len(parts) {
			return parts[i]
		}
		return ""
	}
	switch kind {
	case "%layout-change":
		a.mu.Lock()
		vw, vp := a.viewWindow, a.viewPane
		a.mu.Unlock()
		if arg(1) != vw || vp == "" {
			break
		}
		layoutStr := arg(3)
		if layoutStr == "" {
			layoutStr = arg(2)
		}
		panes, err := ParseLayout(layoutStr)
		sz, ok := panes[vp]
		if err != nil || !ok {
			a.scheduleReseed()
			break
		}
		a.mu.Lock()
		changed := !a.hasPaneSize || sz != a.paneSize
		widthChanged := !a.hasPaneSize || sz[0] != a.paneSize[0]
		a.paneSize = sz
		a.hasPaneSize = true
		a.lastOwner = a.cfg.Sizes.IsOwner(a.cfg.SID, a.me)
		owner := a.lastOwner
		a.mu.Unlock()
		if changed {
			a.sendCtl(map[string]any{"t": "size", "cols": sz[0], "rows": sz[1], "owner": owner})
			if widthChanged {
				a.scheduleReseed()
			}
		} else {
			a.reportOwner()
		}
	case "%window-pane-changed":
		a.mu.Lock()
		vw, vp := a.viewWindow, a.viewPane
		a.mu.Unlock()
		if arg(1) == vw && arg(2) != vp {
			a.seed(arg(2), nil)
		}
	case "%session-window-changed":
		if arg(1) != a.cfg.SID {
			break
		}
		a.mu.Lock()
		vw := a.viewWindow
		a.mu.Unlock()
		if arg(2) != vw {
			a.seed(arg(2), nil)
		}
		if a.cfg.Sizes.IsOwner(a.cfg.SID, a.me) {
			a.imposeSize()
		}
	case "%session-changed":
		if arg(1) != a.cfg.SID {
			a.End("ended")
		}
	case "%pause":
		pane := arg(1)
		a.mu.Lock()
		a.pausedPanes[pane] = true
		vp := a.viewPane
		a.mu.Unlock()
		if pane == vp {
			a.continuePane()
		}
	case "%continue":
		a.mu.Lock()
		delete(a.pausedPanes, arg(1))
		a.mu.Unlock()
	case "%pane-mode-changed":
		pane := arg(1)
		a.mu.Lock()
		if pane != a.viewPane {
			a.mu.Unlock()
			break
		}
		a.inMode = true
		a.mu.Unlock()
		go func() {
			res := <-a.command([]string{fmt.Sprintf("display-message -p -t '%s' '#{pane_in_mode}'", pane)}, nil)
			if len(res) > 0 && res[0].ok && len(res[0].lines) > 0 {
				a.mu.Lock()
				if a.viewPane == pane {
					a.inMode = strings.TrimSpace(string(res[0].lines[0])) != "0"
				}
				a.mu.Unlock()
			}
		}()
	case "%subscription-changed":
		a.onSubscription(full)
	case "%exit":
		a.End("")
	}
}

func (a *Attachment) onOutput(pane string, data []byte) {
	a.mu.Lock()
	skip := pane != a.viewPane || a.dropping > 0 || a.pausedPanes[pane]
	a.mu.Unlock()
	if skip {
		return
	}
	out := a.tf.Push(tmux.UnescapeOctal(data))
	if len(out) > 0 {
		a.queueOutput(out)
	}
}

func (a *Attachment) queueOutput(data []byte) {
	a.outMu.Lock()
	if a.outClosed {
		a.outMu.Unlock()
		return
	}
	a.outBuf = append(a.outBuf, data...)
	var buf []byte
	if len(a.outBuf) >= outCoalesceMaxBytes {
		if a.outTimer != nil {
			a.outTimer.Stop()
			a.outTimer = nil
		}
		buf = a.outBuf
		a.outBuf = nil
	} else if a.outTimer == nil {
		a.outTimer = time.AfterFunc(outCoalesceWindow, a.flushOutput)
	}
	a.outMu.Unlock()
	if len(buf) > 0 {
		_ = a.ws.SendBinary(buf)
	}
}

func (a *Attachment) flushOutput() {
	a.outMu.Lock()
	if a.outClosed {
		a.outMu.Unlock()
		return
	}
	if a.outTimer != nil {
		a.outTimer.Stop()
		a.outTimer = nil
	}
	buf := a.outBuf
	a.outBuf = nil
	a.outMu.Unlock()
	if len(buf) > 0 {
		_ = a.ws.SendBinary(buf)
	}
}

func (a *Attachment) sendSeedBinary(data []byte) {
	a.outMu.Lock()
	if a.outClosed {
		a.outMu.Unlock()
		return
	}
	if a.outTimer != nil {
		a.outTimer.Stop()
		a.outTimer = nil
	}
	a.outBuf = nil
	a.outMu.Unlock()
	if len(data) > 0 {
		_ = a.ws.SendBinary(data)
	}
}

func (a *Attachment) dropOutput() {
	a.outMu.Lock()
	if a.outTimer != nil {
		a.outTimer.Stop()
		a.outTimer = nil
	}
	a.outBuf = nil
	a.outMu.Unlock()
}

func (a *Attachment) closeOutput() {
	a.outMu.Lock()
	a.outClosed = true
	if a.outTimer != nil {
		a.outTimer.Stop()
		a.outTimer = nil
	}
	a.outBuf = nil
	a.outMu.Unlock()
}
