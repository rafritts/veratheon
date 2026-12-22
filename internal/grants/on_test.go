package grants

import (
	"context"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

func TestParseOn(t *testing.T) {
	cases := []struct{ in, kind, name string }{
		{"finance/", "folder", "finance/"},
		{"/finance/reports", "folder", "finance/reports/"},
		{"table leads", "table", "leads"},
		{"area general", "area", "general"},
		{"general", "", "general"},
	}
	for _, c := range cases {
		o, err := ParseOn("on", c.in)
		if err != nil || o.Kind != c.kind || o.Name != c.name {
			t.Errorf("ParseOn(%q) = %+v, %v", c.in, o, err)
		}
	}
	for _, bad := range []string{"", "library/", "library/x", "a b"} {
		if _, err := ParseOn("on", bad); obs.CodeOf(err) != obs.BadRequest {
			t.Errorf("ParseOn(%q) = %v", bad, err)
		}
	}
}

func TestParseWant(t *testing.T) {
	for _, in := range []any{
		map[string]any{"level": "Write", "on": "finance/"},
		"write on finance/",
		"write finance/",
	} {
		w, err := ParseWant("want", in)
		if err != nil || w.String() != "write on finance/" {
			t.Errorf("ParseWant(%v) = %v, %v", in, w, err)
		}
	}
	for _, bad := range []any{map[string]any{"level": "own", "on": "x/"}, map[string]any{"level": "read"}, "read", 42, "write on library/"} {
		if _, err := ParseWant("want", bad); obs.CodeOf(err) != obs.BadRequest {
			t.Errorf("ParseWant(%v) = %v", bad, err)
		}
	}
}

func TestResolveABareName(t *testing.T) {
	conn := workspace(t)
	ctx := context.Background()
	if o, err := Resolve(ctx, conn, On{Name: "general"}); err != nil || o.Kind != "area" {
		t.Fatalf("an area by name: %+v %v", o, err)
	}
	if _, err := Resolve(ctx, conn, On{Name: "nothing"}); obs.CodeOf(err) != obs.NotFound {
		t.Fatalf("neither: %v", err)
	}
}

// Conventions: every principal reads library/; only the Chief of Staff, the
// librarian and the human write it, none of them as an override; no Grant
// can be made on it.
func TestConventionsAreReadByAllWrittenByTheTop(t *testing.T) {
	conn := workspace(t)
	cases := []struct {
		who     string
		level   Level
		allowed bool
	}{
		{"cs", Read, true}, {"g", Read, true}, {"cs", Write, false}, {"g", Write, false},
		{"lib", Write, true}, {"cos", Write, true}, {"h", Write, true}, {"lib", Manage, true},
	}
	for _, c := range cases {
		d, err := Decide(context.Background(), conn, who(t, conn, c.who), c.level, Item("library/how-grants-are-made"))
		if err != nil {
			t.Fatal(err)
		}
		if d.Allowed != c.allowed || d.Override {
			t.Errorf("%s %s library/: allowed=%v override=%v", c.who, c.level, d.Allowed, d.Override)
		}
	}
}

// An error names the argument the bot sent, never another, and shows a
// form that works: a desk refusal once named on=, which the bot never sent.
func TestParseErrorsNameTheArgument(t *testing.T) {
	_, err := ParseWant("want", "read on finance/ through group finance, for the invoice report")
	msg := err.Error()
	for _, w := range []string{"argument want", `"read on finance/"`, "belong in ask or why"} {
		if !strings.Contains(msg, w) {
			t.Errorf("want error lacks %q: %s", w, msg)
		}
	}
	if strings.Contains(msg, "argument on") {
		t.Errorf("want error names on: %s", msg)
	}
	if _, err := ParseOn("at", "two words"); !strings.Contains(err.Error(), "argument at must be one place") || !strings.Contains(err.Error(), "such as finance/") {
		t.Errorf("on error: %v", err)
	}
}
