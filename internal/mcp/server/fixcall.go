package server

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// fixValueBytes is the longest value of the caller's own a fix repeats;
// a longer one is cut and ends in …, for the caller to put back.
const fixValueBytes = 60

// fixFromCall is the fix for an argument refused at the door, made from
// the call the bot sent rather than from the op's example: its own ids
// and names, with each unknown argument renamed to the one argument it is
// closest to (when that one was not sent too) or left out, and the value
// of a bad argument replaced by a valid one (… when it was not sent). A
// closer told it could not send text= was once shown an example about
// another note entirely. A
// required argument not sent is shown as …, to fill in; pat is never
// repeated.
func fixFromCall(v verb.Verb, op verb.Op, raw map[string]any, unknown []string, bad string) answer.Call {
	rename := map[string]string{}
	declared := make([]string, 0, len(op.Args))
	for _, a := range op.Args {
		declared = append(declared, a.Name)
	}
	for _, u := range unknown {
		if c := closest(u, declared); len(c) == 1 {
			if _, sent := raw[c[0]]; !sent {
				rename[c[0]] = u
			}
		}
	}
	c := answer.Call{Verb: v.Name, Op: op.Name}
	for _, a := range op.Args {
		val, sent := raw[a.Name]
		if from, ok := rename[a.Name]; ok {
			val, sent = raw[from], true
		}
		switch {
		case a.Name == bad:
			ex := verb.ExampleValue(a)
			if !sent || strings.HasPrefix(ex, "<") {
				ex = "…"
			}
			if m, ok := mend(a, val, sent); ok {
				ex = m
			}
			c.Args = append(c.Args, answer.Arg{Name: a.Name, Value: ex})
		case sent:
			c.Args = append(c.Args, answer.Arg{Name: a.Name, Value: fixValue(val)})
		case a.Required:
			c.Args = append(c.Args, answer.Arg{Name: a.Name, Value: "…"})
		}
	}
	for _, a := range verb.Universal {
		if val, sent := raw[a.Name]; sent && a.Name != "pat" {
			c.Args = append(c.Args, answer.Arg{Name: a.Name, Value: fixValue(val)})
		}
	}
	return c
}

// fixValue writes a value the bot sent as a call line shows it, cut when
// long.
func fixValue(v any) string {
	var s string
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		s = scrub(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return "…"
		}
		if len(b) > fixValueBytes {
			if b[0] == '[' {
				return "[…]"
			}
			return "{…}"
		}
		return scrub(string(b))
	}
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i] + "…"
	}
	if len(s) > fixValueBytes {
		cut := fixValueBytes
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}

// badName is the argument a Build error names ("argument id must be …"),
// or "".
func badName(msg string) string {
	rest, ok := strings.CutPrefix(strings.ToLower(msg), "argument ")
	if !ok {
		return ""
	}
	end := strings.IndexFunc(rest, func(r rune) bool { return !(r == '_' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') })
	if end < 0 {
		return rest
	}
	return rest[:end]
}

// mend is the caller's own value made valid by the argument's Mend, when
// it has one and the value sent can be.
func mend(a verb.Arg, val any, sent bool) (string, bool) {
	if a.Mend == nil || !sent {
		return "", false
	}
	m, ok := a.Mend(val)
	if !ok || len(m) > 2*fixValueBytes {
		return "", false
	}
	return m, true
}
