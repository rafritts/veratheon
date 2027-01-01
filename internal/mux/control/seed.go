package control

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

const esc = "\x1b"

var stateFields = []string{
	"pane_id", "window_id", "pane_width", "pane_height", "alternate_on", "alternate_saved_x",
	"alternate_saved_y", "cursor_x", "cursor_y", "cursor_flag", "keypad_cursor_flag", "keypad_flag",
	"insert_flag", "wrap_flag", "origin_flag", "scroll_region_upper", "scroll_region_lower",
	"mouse_standard_flag", "mouse_button_flag", "mouse_all_flag", "mouse_sgr_flag", "mouse_utf8_flag",
	"bracket_paste_flag", "cursor_shape", "cursor_blinking", "history_size", "window_width",
	"window_height", "pane_in_mode",
}

func stateFormat() string {
	parts := make([]string, len(stateFields))
	for i, f := range stateFields {
		parts[i] = "#{" + f + "}"
	}
	return strings.Join(parts, " ")
}

func parseState(lines [][]byte) map[string]string {
	st := make(map[string]string, len(stateFields))
	var vals []string
	if len(lines) > 0 {
		vals = strings.Split(string(lines[0]), " ")
	}
	for i, f := range stateFields {
		if i < len(vals) {
			st[f] = vals[i]
		} else {
			st[f] = ""
		}
	}
	return st
}

// ParseLayout parses a tmux layout string into paneID -> [width, height].
func ParseLayout(s string) (map[string][2]int, error) {
	comma := strings.IndexByte(s, ',')
	if comma < 0 {
		return nil, obs.E(obs.BadRequest, "bad layout", nil)
	}
	panes := map[string][2]int{}
	i := comma + 1
	readInt := func() (int, error) {
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return 0, obs.E(obs.BadRequest, "bad layout int", nil)
		}
		return strconv.Atoi(s[start:i])
	}
	var cell func() error
	cell = func() error {
		w, err := readInt()
		if err != nil || i >= len(s) || s[i] != 'x' {
			return obs.E(obs.BadRequest, "bad layout w", err)
		}
		i++
		h, err := readInt()
		if err != nil || i >= len(s) || s[i] != ',' {
			return obs.E(obs.BadRequest, "bad layout h", err)
		}
		i++
		if _, err := readInt(); err != nil || i >= len(s) || s[i] != ',' {
			return obs.E(obs.BadRequest, "bad layout x", err)
		}
		i++
		if _, err := readInt(); err != nil {
			return obs.E(obs.BadRequest, "bad layout y", err)
		}
		if i < len(s) && (s[i] == '{' || s[i] == '[') {
			closeCh := byte('}')
			if s[i] == '[' {
				closeCh = ']'
			}
			i++
			for {
				if err := cell(); err != nil {
					return err
				}
				if i < len(s) && s[i] == ',' {
					i++
					continue
				}
				if i < len(s) && s[i] == closeCh {
					i++
					return nil
				}
				return obs.E(obs.BadRequest, "bad layout container", nil)
			}
		}
		if i >= len(s) || s[i] != ',' {
			return obs.E(obs.BadRequest, "bad layout pane id", nil)
		}
		i++
		id, err := readInt()
		if err != nil {
			return err
		}
		panes[fmt.Sprintf("%%%d", id)] = [2]int{w, h}
		return nil
	}
	if err := cell(); err != nil {
		return nil, err
	}
	return panes, nil
}

func cursorShape(shape, blink string) int {
	b := blink == "1"
	switch shape {
	case "block":
		if b {
			return 1
		}
		return 2
	case "underline":
		if b {
			return 3
		}
		return 4
	case "bar":
		if b {
			return 5
		}
		return 6
	default:
		return 0
	}
}

func modesAndCursor(st map[string]string) string {
	on := func(k string) bool { return st[k] == "1" }
	h, _ := strconv.Atoi(st["pane_height"])
	up, _ := strconv.Atoi(st["scroll_region_upper"])
	low, _ := strconv.Atoi(st["scroll_region_lower"])
	var b strings.Builder
	if h > 0 && up >= 0 && low >= up && low < h && (up != 0 || low != h-1) {
		fmt.Fprintf(&b, "%s[%d;%dr", esc, up+1, low+1)
	} else {
		b.WriteString(esc + "[r")
	}
	writeToggle := func(ok bool, hi, lo string) {
		if ok {
			b.WriteString(hi)
		} else {
			b.WriteString(lo)
		}
	}
	writeToggle(on("origin_flag"), esc+"[?6h", esc+"[?6l")
	writeToggle(on("wrap_flag"), esc+"[?7h", esc+"[?7l")
	writeToggle(on("insert_flag"), esc+"[4h", esc+"[4l")
	writeToggle(on("keypad_cursor_flag"), esc+"[?1h", esc+"[?1l")
	writeToggle(on("keypad_flag"), esc+"=", esc+">")
	b.WriteString(esc + "[?1000l" + esc + "[?1002l" + esc + "[?1003l" + esc + "[?1005l" + esc + "[?1006l")
	if on("mouse_standard_flag") {
		b.WriteString(esc + "[?1000h")
	}
	if on("mouse_button_flag") {
		b.WriteString(esc + "[?1002h")
	}
	if on("mouse_all_flag") {
		b.WriteString(esc + "[?1003h")
	}
	if on("mouse_utf8_flag") {
		b.WriteString(esc + "[?1005h")
	}
	if on("mouse_sgr_flag") {
		b.WriteString(esc + "[?1006h")
	}
	writeToggle(on("bracket_paste_flag"), esc+"[?2004h", esc+"[?2004l")
	fmt.Fprintf(&b, "%s[%d q", esc, cursorShape(st["cursor_shape"], st["cursor_blinking"]))
	cy, _ := strconv.Atoi(st["cursor_y"])
	cx, _ := strconv.Atoi(st["cursor_x"])
	row := cy + 1
	if on("origin_flag") {
		row = cy - up + 1
	}
	if row < 1 {
		row = 1
	}
	col := cx + 1
	if col < 1 {
		col = 1
	}
	fmt.Fprintf(&b, "%s[%d;%dH", esc, row, col)
	writeToggle(on("cursor_flag"), esc+"[?25h", esc+"[?25l")
	return b.String()
}

func paintRows(buf *bytes.Buffer, rows [][]byte, height int) {
	n := min(len(rows), height)
	for r := 0; r < n; r++ {
		if len(rows[r]) == 0 {
			continue
		}
		fmt.Fprintf(buf, "%s[%d;1H", esc, r+1)
		buf.Write(rows[r])
	}
	buf.WriteString(esc + "[0m")
}

// XColour formats "#rrggbb" as "rgb:rrrr/gggg/bbbb" for tmux OSC 10/11 reports.
func XColour(hex string) string {
	h := strings.ToLower(strings.TrimPrefix(hex, "#"))
	if len(h) != 6 {
		return ""
	}
	return fmt.Sprintf("rgb:%s%s/%s%s/%s%s", h[0:2], h[0:2], h[2:4], h[2:4], h[4:6], h[4:6])
}

// TitleFilter strips screen-style "ESC k <name> ESC \" sequences that xterm.js
// does not understand.
type TitleFilter struct {
	mu    sync.Mutex
	inK   bool
	held  []byte
	timer *time.Timer
	late  func([]byte)
}

// NewTitleFilter creates a filter; late is called if a trailing lone ESC times out.
func NewTitleFilter(late func([]byte)) *TitleFilter {
	return &TitleFilter{late: late}
}

// Push filters buf and returns bytes ready to send to xterm.js.
func (tf *TitleFilter) Push(buf []byte) []byte {
	tf.mu.Lock()
	defer tf.mu.Unlock()
	if len(tf.held) > 0 {
		if tf.timer != nil {
			tf.timer.Stop()
			tf.timer = nil
		}
		buf = append(tf.held, buf...)
		tf.held = nil
	}
	if !tf.inK && bytes.IndexByte(buf, 0x1b) < 0 {
		return buf
	}
	var out bytes.Buffer
	i, start := 0, 0
	for i < len(buf) {
		if tf.inK {
			e := bytes.IndexByte(buf[i:], 0x1b)
			if e < 0 {
				i = len(buf)
				start = i
				break
			}
			e += i
			if e+1 >= len(buf) {
				tf.held = []byte{0x1b}
				i, start = len(buf), len(buf)
				break
			}
			if buf[e+1] == '\\' {
				tf.inK = false
				i = e + 2
				start = i
			} else if buf[e+1] == 0x1b {
				i = e + 1
			} else {
				i = e + 2
			}
			continue
		}
		e := bytes.IndexByte(buf[i:], 0x1b)
		if e < 0 {
			break
		}
		e += i
		if e+1 >= len(buf) {
			out.Write(buf[start:e])
			tf.held = []byte{0x1b}
			start, i = len(buf), len(buf)
			tf.timer = time.AfterFunc(15*time.Millisecond, func() {
				tf.mu.Lock()
				h := tf.held
				tf.held = nil
				tf.timer = nil
				tf.mu.Unlock()
				if len(h) > 0 && tf.late != nil {
					tf.late(h)
				}
			})
			break
		}
		if buf[e+1] == 'k' {
			out.Write(buf[start:e])
			tf.inK = true
			i = e + 2
			start = i
			continue
		}
		i = e + 1
	}
	if !tf.inK && start < len(buf) {
		out.Write(buf[start:])
	}
	return out.Bytes()
}

// Reset clears filter state at a fresh seed.
func (tf *TitleFilter) Reset() {
	tf.mu.Lock()
	defer tf.mu.Unlock()
	tf.inK = false
	tf.held = nil
	if tf.timer != nil {
		tf.timer.Stop()
		tf.timer = nil
	}
}
