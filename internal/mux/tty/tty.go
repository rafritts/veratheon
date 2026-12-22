// Package tty reads a pane's terminal modes via stty so autocorrect knows
// whether the foreground program uses canonical line editing or raw mode
// (and detects password prompts where canon=true and echo=false).
package tty

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var (
	ttyRe   = regexp.MustCompile(`^/dev/(tty[a-z]*\d+|pts/\d+)$`)
	eraseRe = regexp.MustCompile(`\berase = (\S+?);`)
	ctrlRe  = regexp.MustCompile(`^\^([@A-Z\[\\\]^_])$`)
)

// Modes describes a tty device's line discipline.
type Modes struct {
	Canon bool   `json:"canon"`
	Echo  bool   `json:"echo"`
	Erase string `json:"erase"`
	UTF8  bool   `json:"utf8"`
}

func controlChar(s string) string {
	if s == "^?" {
		return "\x7f"
	}
	m := ctrlRe.FindStringSubmatch(s)
	if len(m) == 2 {
		return string(rune(m[1][0] - 64))
	}
	return ""
}

// ParseStty parses `stty -a` output from macOS or Linux.
func ParseStty(out string) (Modes, bool) {
	words := map[string]bool{}
	for _, f := range strings.FieldsFunc(out, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == ';' }) {
		words[f] = true
	}
	flag := func(name string) (val bool, ok bool) {
		if words[name] {
			return true, true
		}
		if words["-"+name] {
			return false, true
		}
		return false, false
	}
	canon, okC := flag("icanon")
	echo, okE := flag("echo")
	if !okC || !okE {
		return Modes{}, false
	}
	erase := "\x7f"
	if m := eraseRe.FindStringSubmatch(out); len(m) == 2 {
		erase = controlChar(m[1])
	}
	u8, okU := flag("iutf8")
	if !okU {
		u8 = true
	}
	return Modes{Canon: canon, Echo: echo, Erase: erase, UTF8: u8}, true
}

func sttyBin() string {
	for _, p := range []string{"/bin/stty", "/usr/bin/stty"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "stty"
}

// Read inspects device with `stty -a`. Returns ok=false if unreadable.
func Read(ctx context.Context, device string) (Modes, bool) {
	if !ttyRe.MatchString(device) {
		return Modes{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	flag := "-f"
	if runtime.GOOS == "linux" {
		flag = "-F"
	}
	out, err := exec.CommandContext(ctx, sttyBin(), "-a", flag, device).Output()
	if err != nil {
		return Modes{}, false
	}
	return ParseStty(string(out))
}
