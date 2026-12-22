package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

func openURL(u string) error {
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return errors.New("not a web address")
	}
	var c *exec.Cmd
	if runtime.GOOS == "darwin" {
		c = exec.Command("open", u)
	} else {
		c = exec.Command("xdg-open", u)
	}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

func copyText(s string) error {
	var cands [][]string
	if runtime.GOOS == "darwin" {
		cands = [][]string{{"pbcopy"}}
	} else {
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			cands = append(cands, []string{"wl-copy"})
		}
		cands = append(cands, []string{"xclip", "-selection", "clipboard"}, []string{"xsel", "--clipboard", "--input"})
	}
	for _, c := range cands {
		p, err := exec.LookPath(c[0])
		if err != nil {
			continue
		}
		cmd := exec.Command(p, c[1:]...)
		cmd.Stdin = strings.NewReader(s)
		if err := cmd.Run(); err == nil {
			return nil
		}
	}
	return errors.New("no clipboard tool found")
}

var actionTimeout = map[string]time.Duration{
	"start":   2 * time.Minute,
	"restart": 3 * time.Minute,
	"connect": 2 * time.Minute,
}

func runVeratheon(command []string, args ...string) (string, int, error) {
	if len(command) == 0 {
		return "", -1, errors.New("no veratheon command")
	}
	timeout := actionTimeout[args[0]]
	if timeout == 0 {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := exec.CommandContext(ctx, command[0], append(command[1:], args...)...)
	c.Env = commandEnv(os.Environ())
	c.Stdin = nil
	var out limited
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = -1
		}
		if ctx.Err() != nil {
			return out.String(), -1, fmt.Errorf("took longer than %s", timeout)
		}
	}
	return out.String(), code, nil
}

type limited struct{ bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	if room := 64<<10 - l.Len(); room > 0 {
		if len(p) > room {
			l.Buffer.Write(p[:room])
		} else {
			l.Buffer.Write(p)
		}
	}
	return len(p), nil
}

var signInRE = regexp.MustCompile(`https://\S+`)

func connectResult(out string, code int) (link, words string) {
	if code == 0 {
		return "", "Connected"
	}
	if link = signInRE.FindString(out); link != "" {
		return link, "Sign in, in the browser"
	}
	return "", "Connect failed: see veratheon status"
}

func resultWords(action string, code int, err error) string {
	done := map[string]string{"start": "Started", "restart": "Restarted"}[action]
	what := map[string]string{"start": "Start", "restart": "Restart"}[action]
	if err != nil {
		return what + " " + err.Error()
	}
	if code == 0 {
		return done
	}
	return fmt.Sprintf("%s failed (exit %d): see veratheon logs", what, code)
}
