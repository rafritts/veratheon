package main

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const maxSessions = 8

const (
	ActOpen    = "open"
	ActCopy    = "copy"
	ActRun     = "run"
	ActConnect = "connect"
	ActLogin   = "login"
	ActNotify  = "notify"
	ActQuit    = "quit"
	ActNone    = ""
)

type Item struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Tip     string `json:"tip,omitempty"`
	Enabled bool   `json:"enabled"`
	Check   bool   `json:"check,omitempty"`
	Checked bool   `json:"checked,omitempty"`
	Action  string `json:"action,omitempty"`
	Arg     string `json:"arg,omitempty"`
}

type Model struct {
	Icon    string    `json:"icon"`
	Title   string    `json:"title"`
	Tooltip string    `json:"tooltip"`
	Groups  [4][]Item `json:"groups"`
}

type Inputs struct {
	Snap            Snapshot
	Base            string
	Home            string
	HaveCommand     bool
	Busy            string
	Result          string
	LoginOn         bool
	LoginSupported  bool
	NotifyOn        bool
	NotifySupported bool
	Mac             bool
}

func sessionLabel(s Session, home string) string {
	p := s.Path
	if home != "" && (p == home || strings.HasPrefix(p, home+"/")) {
		p = "~" + strings.TrimPrefix(p, home)
	}
	var l string
	if s.Agent != "" {
		l = firstOf(s.Title, baseName(p), s.Agent)
	} else {
		named := s.Name
		if digitsRE.MatchString(named) {
			named = ""
		}
		l = firstOf(named, abbrevPath(p), s.Name)
	}
	return clip(l, 40)
}

func firstOf(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func baseName(p string) string {
	if p == "" || p == "~" || p == "/" {
		return p
	}
	p = strings.TrimRight(p, "/")
	return p[strings.LastIndex(p, "/")+1:]
}

func abbrevPath(p string) string {
	if p == "" {
		return ""
	}
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		if i == len(parts)-1 || seg == "" || seg == "~" {
			continue
		}
		r := []rune(seg)
		if strings.HasPrefix(seg, ".") && len(r) > 1 {
			parts[i] = string(r[:2])
		} else {
			parts[i] = string(r[:1])
		}
	}
	return strings.Join(parts, "/")
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimRight(string(r[:n-1]), " ") + "…"
}

func waitWhy(s Session) string {
	switch {
	case s.Attention == "notify" && s.Why != "":
		return clip(s.Why, 40)
	case s.Attention == "notify":
		return "sent a notification"
	case s.Attention == "bell":
		return "rang the bell"
	}
	return "waiting for you"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

var busyWords = map[string]string{"restart": "Restarting…", "start": "Starting…", "connect": "Connecting…"}

var digitsRE = regexp.MustCompile(`^\d+$`)
var runRE = regexp.MustCompile(`^(?:Run|Check): (.+?)(?:\s{2,}\(.*\))?$`)
var urlRE = regexp.MustCompile(`https://[^\s)]+[^\s).,;]`)

func IconFor(snap Snapshot) string {
	if !snap.Answered {
		return "stopped"
	}
	waiting := 0
	for _, s := range snap.Sessions {
		if s.Waiting {
			waiting++
		}
	}
	unreachable := snap.Reach != nil && snap.Reach.Known && !snap.Reach.Reachable && !snap.Reach.Maybe
	switch {
	case unreachable && waiting > 0:
		return "unreachable-waiting"
	case unreachable:
		return "unreachable"
	case waiting > 0:
		return "waiting"
	}
	return "running"
}

func BuildModel(in Inputs) Model {
	snap := in.Snap
	m := Model{Icon: IconFor(snap)}
	var waiting, others []Session
	for _, s := range snap.Sessions {
		if s.Waiting {
			waiting = append(waiting, s)
		} else {
			others = append(others, s)
		}
	}
	if in.Mac && snap.Answered && len(waiting) > 0 {
		m.Title = fmt.Sprint(len(waiting))
	}

	var state string
	switch {
	case in.Busy != "":
		state = busyWords[in.Busy]
		if state == "" {
			state = "Working…"
		}
	case in.Result != "":
		state = in.Result
	case !snap.Answered:
		state = "Veratheon is not running"
	case snap.Old:
		state = "Veratheon is running"
	case len(waiting) > 0:
		state = fmt.Sprintf("%d waiting for you · %s", len(waiting), plural(len(snap.Sessions), "session", "sessions"))
	case len(snap.Sessions) == 0:
		state = "Veratheon is running · no sessions"
	default:
		state = "Veratheon is running · " + plural(len(snap.Sessions), "session", "sessions")
	}
	m.Tooltip = "Veratheon: " + state

	g1 := []Item{{Key: "state", Label: state}}
	shown := 0
	for _, s := range append(append([]Session{}, waiting...), others...) {
		if shown == maxSessions {
			break
		}
		label := sessionLabel(s, in.Home)
		if s.Waiting {
			label = "● " + label + " — " + waitWhy(s)
		}
		g1 = append(g1, Item{Key: fmt.Sprintf("session%d", shown), Label: label, Tip: "Opens Veratheon", Enabled: true, Action: ActOpen, Arg: in.Base + "/"})
		shown++
	}
	if rest := len(snap.Sessions) - shown; rest > 0 {
		g1 = append(g1, Item{Key: "more", Label: fmt.Sprintf("%d more…", rest), Enabled: true, Action: ActOpen, Arg: in.Base + "/server"})
	}
	m.Groups[0] = g1

	m.Groups[1] = []Item{
		{Key: "open", Label: "Open Veratheon", Enabled: true, Action: ActOpen, Arg: in.Base + "/"},
		{Key: "server", Label: "Open the server page", Enabled: true, Action: ActOpen, Arg: in.Base + "/server"},
	}

	var g3 []Item
	idle := in.Busy == ""
	if r := snap.Reach; snap.Answered && !snap.Old && r != nil && r.Known {
		if r.Reachable {
			if r.Address != "" {
				g3 = append(g3, Item{Key: "address", Label: "Other devices: " + clip(r.Address, 60), Tip: r.Via})
				g3 = append(g3, Item{Key: "copy", Label: "Copy address", Enabled: true, Action: ActCopy, Arg: r.Address})
			} else {
				g3 = append(g3, Item{Key: "address", Label: "Other devices can reach this host", Tip: r.Via})
			}
		} else {
			head := "Other devices can't reach this host"
			if r.Maybe {
				head = "Other devices may not reach this host"
			} else if r.Yet {
				head = "Other devices can't reach this host yet"
			}
			g3 = append(g3, Item{Key: "reach", Label: head, Tip: r.Why})
			if r.Why != "" {
				g3 = append(g3, Item{Key: "why", Label: clip(capital(r.Why), 60), Tip: r.Why})
			}
			next := r.Next
			wantsConnect := strings.Contains(next, "veratheon connect") || strings.Contains(next, "tyrant connect")
			if wantsConnect && in.HaveCommand {
				g3 = append(g3, Item{Key: "connect", Label: "Connect…", Tip: "Runs veratheon connect and opens the sign-in link", Enabled: idle, Action: ActConnect})
			}
			if mm := runRE.FindStringSubmatch(next); mm != nil && !wantsConnect {
				cmd := mm[1]
				if i := strings.Index(cmd, ". If it is not served, run: "); i >= 0 {
					cmd = cmd[i+len(". If it is not served, run: "):]
				}
				if i := strings.IndexAny(cmd, "(,"); i > 0 {
					cmd = strings.TrimSpace(cmd[:i])
				}
				g3 = append(g3, Item{Key: "next", Label: clip(next, 60), Tip: next})
				g3 = append(g3, Item{Key: "copycmd", Label: "Copy the command", Enabled: true, Action: ActCopy, Arg: cmd})
			} else if u := urlRE.FindString(next); u != "" {
				g3 = append(g3, Item{Key: "next", Label: clip(next, 60), Tip: next})
				g3 = append(g3, Item{Key: "link", Label: "Open " + hostOf(u) + "…", Enabled: true, Action: ActOpen, Arg: u})
			} else if next != "" && !(wantsConnect && in.HaveCommand) {
				g3 = append(g3, Item{Key: "next", Label: clip(next, 60), Tip: next})
			}
		}
	}
	if in.HaveCommand {
		if !snap.Answered {
			g3 = append(g3, Item{Key: "start", Label: "Start Veratheon", Enabled: idle, Action: ActRun, Arg: "start"})
		} else {
			g3 = append(g3, Item{Key: "restart", Label: "Restart", Tip: "Runs veratheon restart", Enabled: idle, Action: ActRun, Arg: "restart"})
		}
	} else {
		hint := "To restart, run veratheon on the host"
		if !snap.Answered {
			hint = "To start it, run veratheon start on the host"
		}
		g3 = append(g3, Item{Key: "nocommand", Label: hint})
	}
	m.Groups[2] = g3

	var g4 []Item
	if in.NotifySupported {
		g4 = append(g4, Item{Key: "notify", Label: "Tell me when a session waits", Enabled: true, Check: true, Checked: in.NotifyOn, Action: ActNotify})
	}
	if in.LoginSupported {
		g4 = append(g4, Item{Key: "login", Label: "Open at login", Enabled: true, Check: true, Checked: in.LoginOn, Action: ActLogin})
	}
	quit := "Quit tray icon"
	if in.Mac {
		quit = "Quit menu bar item"
	}
	g4 = append(g4, Item{Key: "quit", Label: quit, Tip: "Veratheon keeps running", Enabled: true, Action: ActQuit})
	m.Groups[3] = g4
	return m
}

func capital(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

func hostOf(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return "the link"
	}
	return p.Host
}

func newlyWaiting(prev map[string]bool, snap Snapshot) []Session {
	if prev == nil || !snap.Answered {
		return nil
	}
	var out []Session
	for _, s := range snap.Sessions {
		if s.Waiting && !prev[s.ID] {
			out = append(out, s)
		}
	}
	return out
}

func waitingSet(snap Snapshot) map[string]bool {
	m := map[string]bool{}
	for _, s := range snap.Sessions {
		if s.Waiting {
			m[s.ID] = true
		}
	}
	return m
}
