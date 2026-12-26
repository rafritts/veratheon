package tmux

import (
	"bytes"
	"testing"
)

func TestParseFields(t *testing.T) {
	raw := []byte(`\$1 hello\ world foo\\bar \\$2 \011tab` + "\n" + `\$2 plain` + "\n")
	rows := ParseFields(raw)
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(rows))
	}
	want0 := []string{"$1", "hello world", `foo\bar`, "$2", "\ttab"}
	for i, w := range want0 {
		if rows[0][i] != w {
			t.Fatalf("row0[%d] = %q, want %q", i, rows[0][i], w)
		}
	}
	if rows[1][0] != "$2" || rows[1][1] != "plain" {
		t.Fatalf("row1 = %q", rows[1])
	}
}

func TestParseOutputAndUnescape(t *testing.T) {
	f, ok := ParseOutput([]byte(`%output %12 hello\015\012\134ok`))
	if !ok || f.Pane != "%12" {
		t.Fatalf("parse output failed: %+v %v", f, ok)
	}
	got := UnescapeOctal(f.Data)
	if !bytes.Equal(got, []byte("hello\r\n\\ok")) {
		t.Fatalf("unescape = %q", got)
	}
	f2, ok := ParseOutput([]byte(`%extended-output %3 120 : hi\012`))
	if !ok || f2.Pane != "%3" || string(UnescapeOctal(f2.Data)) != "hi\n" {
		t.Fatalf("extended output = %+v %v", f2, ok)
	}
}

func TestCleanEnvLocalePrecedence(t *testing.T) {
	got := cleanEnv([]string{"LANG=en_US.UTF-8", "LC_ALL=C", "TMUX=/tmp/sock,1,0", "HOME=/tmp"})
	hasUTF := false
	for _, kv := range got {
		if kv == "LC_ALL=C" || kv == "TMUX=/tmp/sock,1,0" {
			t.Fatalf("unexpected env var retained: %q", kv)
		}
		if kv == "LANG=en_US.UTF-8" {
			hasUTF = true
		}
	}
	if !hasUTF {
		t.Fatalf("expected UTF-8 LANG fallback, got %v", got)
	}
}
