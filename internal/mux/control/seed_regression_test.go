package control

import (
	"strings"
	"testing"
)

func TestModesAndCursorClampsDegenerateGeometry(t *testing.T) {
	out := modesAndCursor(map[string]string{
		"pane_height":         "0",
		"scroll_region_upper": "0",
		"scroll_region_lower": "0",
		"origin_flag":         "1",
		"cursor_y":            "0",
		"cursor_x":            "-2",
	})
	if strings.Contains(out, "\x1b[1;1r") {
		t.Fatalf("expected default reset scroll region when h==0, got %q", out)
	}
	if strings.Contains(out, "\x1b[0;") || strings.Contains(out, "\x1b[-") {
		t.Fatalf("invalid cursor position sequence in %q", out)
	}

	out2 := modesAndCursor(map[string]string{
		"pane_height":         "24",
		"scroll_region_upper": "5",
		"scroll_region_lower": "20",
		"origin_flag":         "1",
		"cursor_y":            "2",
		"cursor_x":            "0",
	})
	if !strings.Contains(out2, "\x1b[1;1H") {
		t.Fatalf("expected clamped 1;1H when cy < up under origin_flag, got %q", out2)
	}
}
