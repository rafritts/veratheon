package storage

import "testing"

func TestDisposition(t *testing.T) {
	cases := map[string]string{
		"acme.sqlite":   `attachment; filename="acme.sqlite"; filename*=UTF-8''acme.sqlite`,
		"q3 report.pdf": `attachment; filename="q3 report.pdf"; filename*=UTF-8''q3%20report.pdf`,
		`a"b\c.txt`:     `attachment; filename="a_b_c.txt"; filename*=UTF-8''a%22b%5Cc.txt`,
		"café.sqlite":   `attachment; filename="caf_.sqlite"; filename*=UTF-8''caf%C3%A9.sqlite`,
	}
	for in, want := range cases {
		if got := Disposition(in); got != want {
			t.Errorf("Disposition(%q) = %q, want %q", in, got, want)
		}
	}
}
