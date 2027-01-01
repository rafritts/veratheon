// Command veratheon-tray puts Veratheon in the macOS menu bar and Linux system tray.
//
// It polls GET /api/host/overview on the local loopback port and renders the Veratheon
// flag as a monochrome macOS template icon (solid ink with carved-out diagonal slants)
// or a color flag on Linux panels.
//
//	veratheon-tray [--port N | --url URL]
//	veratheon-tray --print-state
//	veratheon-tray login on [--start]
//	veratheon-tray login off [--stop]
//	veratheon-tray login status
//	veratheon-tray status
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"fyne.io/systray"
)

var (
	buildVersion = "dev"
	buildGit     = ""
)

func trayBuildID() string {
	v := strings.TrimSpace(buildVersion)
	g := strings.TrimSpace(buildGit)
	if v == "" {
		return g
	}
	if g != "" && g != v && !strings.Contains(v, "+"+g) {
		return v + "+" + g
	}
	return v
}

func main() {
	os.Exit(run(os.Args[1:]))
}

type App struct {
	cfgDir   string
	home     string
	base     string
	port     int
	autoPort bool
	client   *Client
	command  []string
	login    LoginItem
	log      *log.Logger
	ui       *trayUI

	mu          sync.Mutex
	snap        Snapshot
	busy        string
	result      string
	resultUntil time.Time
	notifyOn    bool
	prevWaiting map[string]bool
	self        selfFile
	refresh     chan struct{}
}

func run(args []string) int {
	home, _ := os.UserHomeDir()
	cfg := configDir(os.Getenv, home)

	if len(args) > 0 && (args[0] == "login" || args[0] == "status") {
		return loginCommand(args, cfg, home)
	}

	fs := flag.NewFlagSet("veratheon-tray", flag.ContinueOnError)
	port := fs.Int("port", 0, "the port Veratheon listens on (default: 8372 or agent.json)")
	url := fs.String("url", os.Getenv("VERATHEON_TRAY_URL"), "Veratheon address instead of loopback port")
	printState := fs.Bool("print-state", false, "read once, print what the tray would show (JSON), and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	base := *url
	if base == "" {
		p := *port
		if p == 0 {
			p = servicePort(os.Getenv, cfg)
		}
		base = "http://127.0.0.1:" + strconv.Itoa(p)
	}
	bin, _ := os.Executable()
	if r, err := filepath.EvalSymlinks(bin); err == nil {
		bin = r
	}
	a := &App{
		cfgDir:   cfg,
		home:     home,
		base:     base,
		port:     *port,
		autoPort: *url == "" && *port == 0,
		client:   newClient(base),
		command:  veratheonCommand(os.Getenv, home, bin),
		login:    LoginItem{Bin: bin, ConfigDir: cfg, Home: home},
		refresh:  make(chan struct{}, 1),
	}
	a.notifyOn = loadSettings(cfg).notify()

	if *printState {
		a.log = log.New(io.Discard, "", 0)
		a.snap = a.client.Read()
		out := struct {
			Base     string   `json:"base"`
			Command  bool     `json:"command"`
			Snapshot Snapshot `json:"snapshot"`
			Model    Model    `json:"model"`
		}{base, a.command != nil, a.snap, a.model()}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		_ = enc.Encode(out)
		return 0
	}

	lock, err := acquireLock(cfg)
	if errors.Is(err, errLocked) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "veratheon-tray:", err)
		return 1
	}
	defer lock.Release()
	a.log = openLog(cfg)
	a.log.Printf("start: %s, reading %s, veratheon command: %v", runtime.GOOS, base, a.command != nil)
	a.self = selfStat()
	a.ui = &trayUI{}
	systray.Run(a.ready, func() { a.log.Printf("quit") })
	return 0
}

func openLog(cfg string) *log.Logger {
	p := filepath.Join(cfg, "tray.log")
	if st, err := os.Stat(p); err == nil && st.Size() > 256<<10 {
		_ = os.Rename(p, p+".1")
	}
	var w io.Writer = io.Discard
	if f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		w = f
	}
	if st, err := os.Stderr.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
		w = io.MultiWriter(w, os.Stderr)
	}
	return log.New(w, "veratheon-tray: ", log.LstdFlags)
}

func (a *App) inputs() Inputs {
	return Inputs{
		Snap:            a.snap,
		Base:            a.base,
		Home:            a.home,
		HaveCommand:     a.command != nil,
		Busy:            a.busy,
		Result:          a.resultNow(),
		LoginOn:         loginSupported() && a.login.IsOn(),
		LoginSupported:  loginSupported(),
		NotifyOn:        a.notifyOn,
		NotifySupported: notifySupported,
		Mac:             runtime.GOOS == "darwin",
		Build:           trayBuildID(),
	}
}

func (a *App) resultNow() string {
	if a.result != "" && time.Now().Before(a.resultUntil) {
		return a.result
	}
	return ""
}

func (a *App) model() Model { return BuildModel(a.inputs()) }

func (a *App) ready() {
	setAccessory()
	if runtime.GOOS != "darwin" {
		systray.SetTitle("Veratheon")
	}
	a.ui.build(a.click)
	// Read initial live status before first apply so the tray never flashes
	// "Veratheon is not running" when Veratheon is already up (and never snapshots
	// stale "stopped" state into Linux D-Bus StatusNotifierItem properties).
	snap := a.client.Read()
	a.mu.Lock()
	a.snap = snap
	if snap.Answered {
		a.prevWaiting = waitingSet(snap)
	}
	initModel := a.model()
	a.mu.Unlock()
	a.ui.apply(initModel)
	if snap.Answered {
		a.log.Printf("veratheon answers")
	}
	if runtime.GOOS == "linux" {
		// fyne.io/systray assigns instance.props after ready() returns; re-push icon
		// and tooltip once D-Bus properties are exported so early transitions aren't dropped.
		time.AfterFunc(500*time.Millisecond, a.ui.reapplyIconTooltip)
	}
	go func() {
		for range systray.TrayOpenedCh {
			a.poke()
		}
	}()
	go a.loop()
}

func (a *App) poke() {
	select {
	case a.refresh <- struct{}{}:
	default:
	}
}

func (a *App) pollClient() Snapshot {
	snap := a.client.Read()
	if !snap.Answered && a.autoPort {
		if p := servicePort(os.Getenv, a.cfgDir); p > 0 {
			nextBase := "http://127.0.0.1:" + strconv.Itoa(p)
			if nextBase != a.base {
				a.mu.Lock()
				a.base = nextBase
				a.client = newClient(nextBase)
				a.mu.Unlock()
				snap = a.client.Read()
			}
		}
	}
	return snap
}

func (a *App) loop() {
	quiet := 0
	for {
		snap := a.pollClient()
		a.mu.Lock()
		was := a.snap.Answered
		fresh := newlyWaiting(a.prevWaiting, snap)
		if snap.Answered {
			a.prevWaiting = waitingSet(snap)
		}
		a.snap = snap
		notifyOn := a.notifyOn
		m := a.model()
		busy := a.busy
		a.mu.Unlock()
		a.ui.apply(m)
		if was != snap.Answered {
			a.log.Printf("veratheon %s", map[bool]string{true: "answers", false: "does not answer"}[snap.Answered])
		}
		if notifyOn && notifySupported {
			for _, s := range fresh {
				body := sessionLabel(s, a.home) + ": " + waitWhy(s)
				go func(msg string) {
					if err := notify("Veratheon", msg); err != nil {
						a.log.Printf("notification: %v", err)
					}
				}(body)
			}
		}
		if busy == "" && a.self.changed() {
			a.log.Printf("a new build of the tray helper is in place: restarting it")
			if err := reexec(a.self.path); err != nil {
				a.log.Printf("could not restart new build: %v", err)
				a.self = selfStat()
			}
		}
		wait := 3 * time.Second
		if !snap.Answered {
			quiet++
			wait = time.Duration(min(3*quiet, 15)) * time.Second
		} else {
			quiet = 0
		}
		select {
		case <-time.After(wait):
		case <-a.refresh:
		}
	}
}

func (a *App) setResult(words string, d time.Duration) {
	a.mu.Lock()
	a.result, a.resultUntil = words, time.Now().Add(d)
	a.mu.Unlock()
	a.poke()
	time.AfterFunc(d+100*time.Millisecond, a.poke)
}

func (a *App) click(it Item) {
	switch it.Action {
	case ActOpen:
		if err := openURL(it.Arg); err != nil {
			a.log.Printf("open: %v", err)
		}
	case ActCopy:
		if err := copyText(it.Arg); err != nil {
			a.log.Printf("copy: %v", err)
			a.setResult("Could not copy: no clipboard tool", 6*time.Second)
		} else {
			a.setResult("Copied", 4*time.Second)
		}
	case ActRun:
		action := it.Arg
		a.mu.Lock()
		if a.busy != "" {
			a.mu.Unlock()
			return
		}
		a.busy = action
		a.mu.Unlock()
		a.poke()
		go a.runAction(action)
	case ActLogin:
		var err error
		if a.login.IsOn() {
			err = a.login.Remove(false)
		} else {
			err = a.login.Write(false)
		}
		if err != nil {
			a.log.Printf("open at login: %v", err)
			a.setResult("Could not change Open at login", 6*time.Second)
		}
		a.poke()
	case ActNotify:
		a.mu.Lock()
		a.notifyOn = !a.notifyOn
		on := a.notifyOn
		a.mu.Unlock()
		saveSettings(a.cfgDir, settings{Notify: &on})
		a.poke()
	case ActQuit:
		systray.Quit()
	}
}

func (a *App) runAction(action string) {
	args := []string{action}
	if a.port > 0 && (action == "start" || action == "restart") {
		args = append(args, "--port", strconv.Itoa(a.port))
	}
	a.log.Printf("running: veratheon %s", strings.Join(args, " "))
	_, code, err := runVeratheon(a.command, args...)
	a.log.Printf("veratheon %s: exit %d%s", action, code, map[bool]string{true: " (" + fmt.Sprint(err) + ")", false: ""}[err != nil])
	words := resultWords(action, code, err)
	a.mu.Lock()
	a.busy = ""
	a.mu.Unlock()
	a.setResult(words, 20*time.Second)
}

type settings struct {
	Notify *bool `json:"notify,omitempty"`
}

func (s settings) notify() bool { return s.Notify == nil || *s.Notify }

func loadSettings(cfg string) settings {
	var s settings
	b, err := os.ReadFile(filepath.Join(cfg, "tray.json"))
	if err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func saveSettings(cfg string, s settings) {
	b, _ := json.MarshalIndent(s, "", "  ")
	_ = os.MkdirAll(cfg, 0o700)
	_ = os.WriteFile(filepath.Join(cfg, "tray.json"), append(b, '\n'), 0o600)
}

func itemName() string {
	if runtime.GOOS == "darwin" {
		return "Menu bar item"
	}
	return "Tray icon"
}

func statusLine(on bool, pid int) string {
	switch {
	case on && pid > 0:
		return itemName() + ": on, opens at login"
	case on:
		return itemName() + ": opens at login, not running now (veratheon tray starts it)"
	case pid > 0:
		return itemName() + ": running, not at login (veratheon tray on keeps it)"
	}
	return itemName() + ": off (veratheon tray on shows it, and at every login)"
}

func loginCommand(args []string, cfg, home string) int {
	bin, _ := os.Executable()
	if r, err := filepath.EvalSymlinks(bin); err == nil {
		bin = r
	}
	l := LoginItem{Bin: bin, ConfigDir: cfg, Home: home}
	if args[0] == "status" {
		fmt.Println(statusLine(l.IsOn(), runningPid(cfg)))
		return 0
	}
	verb := ""
	if len(args) > 1 {
		verb = args[1]
	}
	now := len(args) > 2 && ((verb == "on" && args[2] == "--start") || (verb == "off" && args[2] == "--stop"))
	switch verb {
	case "on":
		if err := l.Write(now); err != nil {
			fmt.Fprintln(os.Stderr, "veratheon-tray:", err)
			return 1
		}
		if now && runtime.GOOS != "darwin" && runningPid(cfg) == 0 {
			if err := startDetached(bin); err != nil {
				fmt.Fprintln(os.Stderr, "veratheon-tray: could not start it now:", err)
			}
		}
		if p := l.Path(runtime.GOOS); p != "" {
			fmt.Printf("%s: on, opens at login (%s)\n", itemName(), homeRel(p, home))
		} else {
			fmt.Printf("%s: on, opens at login\n", itemName())
		}
	case "off":
		if err := l.Remove(now); err != nil {
			fmt.Fprintln(os.Stderr, "veratheon-tray:", err)
			return 1
		}
		if now {
			_ = stopPid(runningPid(cfg))
		}
		fmt.Printf("%s: off\n", itemName())
	case "status", "":
		fmt.Println(statusLine(l.IsOn(), runningPid(cfg)))
	default:
		fmt.Fprintln(os.Stderr, "Usage: veratheon-tray login on|off|status")
		return 2
	}
	return 0
}

func homeRel(p, home string) string {
	if home != "" && len(p) > len(home) && p[:len(home)+1] == home+"/" {
		return "~" + p[len(home):]
	}
	return p
}

func startDetached(bin string) error {
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no desktop in this shell; it starts at the next login")
	}
	c := exec.Command(bin)
	c.Stdin, c.Stdout, c.Stderr = nil, nil, nil
	detach(c)
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}
