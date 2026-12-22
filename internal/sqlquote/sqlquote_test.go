package sqlquote

import "testing"

func TestIdent(t *testing.T) {
	for in, want := range map[string]string{
		"":           `""`,
		"orders":     `"orders"`,
		"order":      `"order"`,
		`say "hi"`:   `"say ""hi"""`,
		"it's":       `"it's"`,
		"café table": `"café table"`,
	} {
		if got := Ident(in); got != want {
			t.Errorf("Ident(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestName(t *testing.T) {
	for in, want := range map[string]string{
		"":         `""`, // nothing to write bare
		"orders":   "orders",
		"_x9":      "_x9",
		"Mixed_1":  "Mixed_1",
		"9lives":   `"9lives"`, // a digit may not lead
		"two word": `"two word"`,
		"a-b":      `"a-b"`,
		"café":     `"café"`,
		`q"uote`:   `"q""uote"`,
		"order":    `"order"`, // keywords, in any case
		"Select":   `"Select"`,
		"offset":   `"offset"`,
		"KEY":      `"KEY"`,
		"orderly":  "orderly", // a keyword inside a name is fine
	} {
		if got := Name(in); got != want {
			t.Errorf("Name(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestString(t *testing.T) {
	for in, want := range map[string]string{
		"":         `''`,
		"plain":    `'plain'`,
		"it's":     `'it''s'`,
		"''":       `''''''`,
		`say "hi"`: `'say "hi"'`,
	} {
		if got := String(in); got != want {
			t.Errorf("String(%q) = %s, want %s", in, got, want)
		}
	}
}
