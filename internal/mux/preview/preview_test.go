package preview

import "testing"

func TestShellPreview(t *testing.T) {
	screen := "$ go test ./...\nok github.com/rafritts/veratheon-tyrant\n$ "
	got := For(Input{Text: screen, Command: "zsh", CursorY: 2, Height: 3})
	if len(got) != 2 || got[0] != "$ go test ./..." || got[1] != "ok github.com/rafritts/veratheon-tyrant" {
		t.Fatalf("got %q", got)
	}
}
