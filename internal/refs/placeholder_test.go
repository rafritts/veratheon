package refs

import "testing"

func TestPlaceholder(t *testing.T) {
	for w, want := range map[string]bool{
		"#id": true, "#ID": true, "#n": true, "#N": true, "#<id>": true, "#<item id>": true,
		"#ids": false, "#general/id": false, "#<>": false, "@id": false, "#sales": false, "#nn": false,
	} {
		if got := Placeholder(w); got != want {
			t.Errorf("Placeholder(%q) = %v, want %v", w, got, want)
		}
	}
}
