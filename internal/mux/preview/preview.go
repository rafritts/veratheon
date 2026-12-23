// Package preview chooses up to two short preview lines from the bottom of a
// tmux pane capture for the session list, with sticky hold across redraws.
package preview

import (
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

var (
	logoRe      = regexp.MustCompile(`[▀-▟]{3}`)
	solidRuleRe = regexp.MustCompile(`^\s*─{12,}\s*$`)
	markerRe    = regexp.MustCompile(`^(?:[·•●◦▪▸▹►‣∙⏺✦✧✻✶✳✢✽✱✲⎿└⊙◐◑◒◓*+\-]|⏵⏵)\s+`)
	claudeSpin  = regexp.MustCompile(`^[·✢✳✶✻✽*]\s+(\S.*)$`)
	toolCallRe  = regexp.MustCompile(`^(?:⏺\s+|\s{0,2})([A-Z][\w-]*(?:\s[\w-]+)?\(.*\)?)\s*$`)
	resultRe    = regexp.MustCompile(`^\s*⎿`)
	unboxLeft   = regexp.MustCompile(`^\s*[│┃║|]\s?`)
	unboxRight  = regexp.MustCompile(`\s?[│┃║|]\s*$`)
	promptMark  = regexp.MustCompile(`^\s*[>›❯]\s?`)
	frameTop    = regexp.MustCompile(`^\s*[╭┌┏╔]`)
	frameBot    = regexp.MustCompile(`^\s*[╰└┗╚][─━═]*\s*`)
	bracketPrm  = regexp.MustCompile(`^(\[[^\]]*\][$#%])(?:\s+(.*))?$`)
	ohMyZsh     = regexp.MustCompile(`^\S+(?:\s+git:\([^)]*\))?(?:\s+✗)?\s*`)
	parenGroup  = regexp.MustCompile(`\s*\(([^()]*)\)`)
	hintSep     = regexp.MustCompile(`\s+[·•|]\s+`)
	innerSep    = regexp.MustCompile(`\s*[·•,|]\s*`)
	spaceRun    = regexp.MustCompile(`\s+`)
)

var hintRes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^(?:esc|escape|ctrl|control|shift|tab|enter|return|alt|option|opt|cmd|space|backspace|del|[⌃⌥⇧⌘⏎↵]|\^[A-Z]|[←→↑↓])(?:\s*[+-]\s*\w+)*(?:\s\w)?(?:\s+(?:twice|again|or\s+\S+))?\s+(?:to|for)\s`),
	regexp.MustCompile(`(?i)^\?\s*for\s`),
	regexp.MustCompile(`^/\w+(?:\s+\w+)?$`),
	regexp.MustCompile(`(?i)\b(?:tokens?|ctx|context(?:\s+(?:left|used|window))?)\b`),
	regexp.MustCompile(`^[↑↓]?\s*[\d.,]+\s*[kKmM]?\s*(?:s|ms|m|h|%|tok)$`),
	regexp.MustCompile(`^(?:\d+[hms]\s*)+$`),
	regexp.MustCompile(`(?i)^(?:low|medium|high|xhigh|max)\b.*\beffort\b|^\W*(?:low|medium|high|xhigh|max)$`),
}

var shells = map[string]bool{
	"zsh": true, "bash": true, "fish": true, "sh": true, "dash": true,
	"ksh": true, "mksh": true, "tcsh": true, "csh": true, "nu": true,
	"xonsh": true, "login": true, "elvish": true,
}

// IsShell reports whether cmd is an interactive shell basename.
func IsShell(cmd string) bool { return shells[strings.TrimPrefix(cmd, "-")] }

// CleanText strips icon PUA glyphs, box/braille art, control chars, and filler.
func CleanText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Co, r) || r == '\ufffd' {
			b.WriteByte(' ')
			continue
		}
		if (r >= 0x2500 && r <= 0x259f) || (r >= 0x2800 && r <= 0x28ff) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(spaceRun.ReplaceAllString(b.String(), " "))
}

func meaningful(s string) bool {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
			if n >= 2 {
				return true
			}
		}
	}
	return false
}

func isRule(raw string) bool {
	t := strings.TrimSpace(raw)
	runes := []rune(t)
	if len(runes) < 12 {
		return false
	}
	n := 0
	for _, r := range runes {
		if (r >= 0x2500 && r <= 0x257f) || r == '-' || r == '=' || r == '_' || r == '~' || r == '·' || r == '.' {
			n++
		}
	}
	return float64(n)/float64(len(runes)) > 0.9
}

func isHintPart(p string) bool {
	p = strings.TrimSpace(p)
	for _, re := range hintRes {
		if re.MatchString(p) {
			return true
		}
	}
	return false
}

// StripHints drops key hints and token/context meters from a cleaned line.
func StripHints(t string) string {
	t = parenGroup.ReplaceAllStringFunc(t, func(m string) string {
		inner := strings.TrimSpace(m)
		inner = strings.TrimPrefix(strings.TrimSuffix(inner, ")"), "(")
		parts := innerSep.Split(inner, -1)
		valid := 0
		for _, p := range parts {
			if strings.TrimSpace(p) == "" {
				continue
			}
			valid++
			if !isHintPart(p) {
				return m
			}
		}
		if valid > 0 {
			return ""
		}
		return m
	})
	parts := hintSep.Split(t, -1)
	var kept []string
	for _, p := range parts {
		if !isHintPart(p) {
			kept = append(kept, p)
		}
	}
	return strings.TrimSpace(strings.Join(kept, " · "))
}

// LineText normalises one screen line for preview display.
func LineText(raw string, hints bool) string {
	if logoRe.MatchString(raw) {
		return ""
	}
	t := markerRe.ReplaceAllString(CleanText(raw), "")
	if hints {
		t = StripHints(t)
	}
	t = strings.TrimSpace(spaceRun.ReplaceAllString(t, " "))
	if !meaningful(t) {
		return ""
	}
	if r := []rune(t); len(r) > 200 {
		t = string(r[:200])
	}
	return t
}

// Input holds the captured pane text and metadata for preview selection.
type Input struct {
	Text      string
	Agent     string
	Command   string
	Alternate bool
	CursorY   int
	Height    int
}

// For chooses up to two preview lines for the pane snapshot.
func For(in Input) []string {
	lines := strings.Split(strings.TrimSuffix(in.Text, "\n"), "\n")
	cursor := -1
	if in.Height > 0 && in.CursorY >= 0 {
		cursor = len(lines) - in.Height + in.CursorY
	}
	var out []string
	switch {
	case in.Agent != "":
		screen := trimEnd(lines)
		if in.Agent == "claude" {
			out = claudeScreen(screen)
		}
		if len(out) == 0 {
			out = genericAgent(screen)
		}
	case in.Alternate:
		out = nil
	default:
		out = shellScreen(lines, cursor, IsShell(in.Command))
	}
	var clean []string
	for _, l := range out {
		if l != "" {
			if r := []rune(l); len(r) > 200 {
				l = string(r[:200])
			}
			clean = append(clean, l)
		}
	}
	if len(clean) > 2 {
		clean = clean[len(clean)-2:]
	}
	return clean
}

func trimEnd(lines []string) []string {
	n := len(lines)
	for n > 0 && strings.TrimSpace(lines[n-1]) == "" {
		n--
	}
	return lines[:n]
}

func unbox(raw string) string {
	return unboxRight.ReplaceAllString(unboxLeft.ReplaceAllString(raw, ""), "")
}

func genericAgent(lines []string) []string {
	n := len(lines)
	for i := n - 1; i >= max(0, n-8); i-- {
		if promptMark.MatchString(unbox(lines[i])) {
			n = i
			break
		}
	}
	var texts []string
	for i := 0; i < n; i++ {
		if isRule(lines[i]) {
			continue
		}
		if t := LineText(unbox(lines[i]), true); t != "" {
			texts = append(texts, t)
		}
	}
	if len(texts) > 2 {
		texts = texts[len(texts)-2:]
	}
	return texts
}

func promptSplit(raw string) (sig, cmd string, ok bool) {
	s := strings.TrimRight(frameBot.ReplaceAllString(raw, ""), " \t")
	if m := bracketPrm.FindStringSubmatch(s); len(m) == 3 {
		return m[1], m[2], true
	}
	fields := strings.Fields(s)
	if len(fields) == 0 || fields[0] == ">" {
		return "", "", false
	}
	first := fields[0]
	lastRune := []rune(first)[len([]rune(first))-1]
	if !strings.ContainsRune("$%#>❯➜λ»›▶→", lastRune) {
		return "", "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(s, first))
	if first == "➜" {
		rest = ohMyZsh.ReplaceAllString(rest, "")
	}
	return first, rest, true
}

func shellScreen(lines []string, cursor int, atPrompt bool) []string {
	sig := ""
	end := len(lines)
	if atPrompt && cursor >= 0 && cursor < len(lines) {
		if s, _, ok := promptSplit(lines[cursor]); ok {
			sig = s
		}
		end = cursor
		if frameBot.MatchString(lines[cursor]) && cursor > 0 && frameTop.MatchString(lines[cursor-1]) {
			end = cursor - 1
		}
	}
	p, cmd := -1, ""
	for i := end - 1; i >= 0; i-- {
		s, c, ok := promptSplit(lines[i])
		if !ok || (sig != "" && s != sig) {
			continue
		}
		if cleaned := LineText(c, false); cleaned != "" {
			p, cmd = i, cleaned
			break
		}
	}
	if p < 0 {
		if atPrompt {
			return nil
		}
		return genericOutput(lines[:end])
	}
	stop := end
	for i := p + 1; i < end; i++ {
		if s, _, ok := promptSplit(lines[i]); ok && (sig == "" || s == sig) {
			if frameBot.MatchString(lines[i]) && i > 0 && frameTop.MatchString(lines[i-1]) {
				stop = i - 1
			} else {
				stop = i
			}
			break
		}
	}
	var outLines []string
	for _, l := range lines[p+1 : stop] {
		if !frameTop.MatchString(l) {
			outLines = append(outLines, l)
		}
	}
	out := []string{"$ " + cmd}
	gen := genericOutput(outLines)
	if len(gen) > 0 {
		out = append(out, gen[len(gen)-1])
	}
	return out
}

func genericOutput(lines []string) []string {
	var out []string
	for _, l := range lines {
		if isRule(l) {
			continue
		}
		if t := LineText(l, false); t != "" {
			out = append(out, t)
		}
	}
	if len(out) > 2 {
		out = out[len(out)-2:]
	}
	return out
}

// Sticky holds the last non-empty preview per pane across brief screen redraws.
type Sticky struct {
	mu     sync.Mutex
	holdMs int64
	last   map[string]stickyEntry
}

type stickyEntry struct {
	lines []string
	at    int64
	kind  string
}

// NewSticky creates a sticky preview cache.
func NewSticky(hold time.Duration) *Sticky {
	if hold <= 0 {
		hold = 6 * time.Second
	}
	return &Sticky{holdMs: hold.Milliseconds(), last: map[string]stickyEntry{}}
}

// Pick returns lines, or holds the previous preview if lines is momentarily empty.
func (s *Sticky) Pick(pane, kind string, lines []string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UnixMilli()
	if prev, ok := s.last[pane]; ok && len(lines) == 0 && prev.kind == kind && len(prev.lines) > 0 && now-prev.at < s.holdMs {
		return prev.lines
	}
	s.last[pane] = stickyEntry{lines: lines, at: now, kind: kind}
	return lines
}

// Keep drops panes that are no longer live.
func (s *Sticky) Keep(live map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for p := range s.last {
		if !live[p] {
			delete(s.last, p)
		}
	}
}
