package mcp

import (
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// helpOp is the op every verb answers at the door; it is not in Ops.
const helpOp = "help"

// callLines are the lines on which an answer offers calls to send.
var callLines = []string{"next:", "fix:", "undo:"}

// helpAbout is op=help's argument.
const helpAbout = "about"

// UnknownCalls returns each call on a next:, fix: or undo: line of a
// rendered answer that names a verb, an op or an argument not in verbs. A
// part of such a line that is plain words rather than a call ("send the
// same call again") is not a call and is left alone. Tests run it on every
// answer they see, so no answer offers a call that would fail today.
func UnknownCalls(verbs []verb.Verb, text string) []string {
	var bad []string
	for _, line := range strings.Split(text, "\n") {
		rest, ok := afterTag(line)
		if !ok {
			continue
		}
		for _, part := range splitCalls(rest) {
			part = strings.TrimSpace(part)
			if problem, isCall := CheckCall(verbs, part); isCall && problem != "" {
				bad = append(bad, part+": "+problem)
			}
		}
	}
	return bad
}

// CheckCall reads s as a call ("note op=read path=a", "look at=@x") and
// says what is wrong with it: a verb, op or argument name the registry
// does not have. isCall is false for plain words.
func CheckCall(verbs []verb.Verb, s string) (problem string, isCall bool) {
	name, op, keys, ok := parseCall(strings.TrimSpace(s))
	if !ok {
		return "", false
	}
	var v verb.Verb
	found := false
	for _, x := range verbs {
		if x.Name == name {
			v, found = x, true
		}
	}
	if !found {
		return "no verb " + name, true
	}
	known := map[string]bool{"op": true}
	for _, a := range verb.Universal {
		known[a.Name] = true
	}
	if op == helpOp {
		known[helpAbout] = true
	} else {
		o, found := v.Find(op)
		if !found {
			if op == "" {
				return name + " needs an op", true
			}
			return name + " has no op " + op, true
		}
		for _, a := range o.Args {
			known[a.Name] = true
		}
		op = o.Name
	}
	for _, k := range keys {
		if !known[k] {
			return name + " op=" + op + " takes no argument " + k, true
		}
	}
	return "", true
}

// afterTag returns what follows a call line's tag, wherever the line is
// indented (a status block, a refusal, a bare next: line).
func afterTag(line string) (string, bool) {
	trimmed := strings.TrimLeft(line, " ")
	for _, tag := range callLines {
		if rest, ok := strings.CutPrefix(trimmed, tag); ok {
			return rest, true
		}
	}
	return "", false
}

// splitCalls splits a line at the " · " between calls, but not inside a
// quoted value, which may hold one.
func splitCalls(s string) []string {
	const sep = " · "
	var parts []string
	inQuote, escaped, start := false, false, 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case escaped:
			escaped = false
		case inQuote && c == '\\':
			escaped = true
		case c == '"':
			inQuote = !inQuote
		case !inQuote && strings.HasPrefix(s[i:], sep):
			parts = append(parts, s[start:i])
			start = i + len(sep)
			i += len(sep) - 1
		}
	}
	return append(parts, s[start:])
}

// parseCall reads "verb op=x name=value ..." as answer.Call.String writes
// it, and returns the argument names other than op. A bare verb is a call
// with no arguments. Anything else is plain words.
func parseCall(s string) (name, op string, keys []string, ok bool) {
	name, rest, _ := strings.Cut(s, " ")
	if name == "" || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz_") != "" {
		return "", "", nil, false
	}
	for rest = strings.TrimSpace(rest); rest != ""; rest = strings.TrimSpace(rest) {
		key, after, found := strings.Cut(rest, "=")
		if !found || key == "" || strings.ContainsAny(key, " ,.:") {
			return "", "", nil, false
		}
		value := after
		if strings.HasPrefix(after, `"`) {
			q, err := strconv.QuotedPrefix(after)
			if err != nil {
				return "", "", nil, false
			}
			value, _ = strconv.Unquote(q)
			rest = after[len(q):]
		} else {
			value, rest, _ = strings.Cut(after, " ")
		}
		if key == "op" && op == "" {
			op = value
		} else if key != "op" {
			keys = append(keys, key)
		}
	}
	return name, op, keys, true
}
