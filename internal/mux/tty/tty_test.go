package tty

import "testing"

func TestParseStty(t *testing.T) {
	sample := "speed 38400 baud; 24 rows; 80 columns;\nlflags: icanon isig iexten -echo -echoe iutf8\ncchars: erase = ^?; intr = ^C;"
	m, ok := ParseStty(sample)
	if !ok {
		t.Fatal("expected parse ok")
	}
	if !m.Canon || m.Echo || m.Erase != "\x7f" || !m.UTF8 {
		t.Fatalf("unexpected modes: %+v", m)
	}
}
