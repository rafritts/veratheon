package answer

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Call is one complete, ready-to-send call, as it is shown on a next: or
// undo: line and inside a refusal's fix. It is written the way the guides
// write calls:
//
//	note op=history path=finance/reports/q3-summary
//
// A bot sends it as the tool named Verb with Op and Args as its arguments.
type Call struct {
	Verb string
	Op   string
	Args []Arg
}

// Arg is one argument of a Call. Order is kept as given, so the argument a
// bot most needs to see comes first.
type Arg struct {
	Name  string
	Value string
}

// C builds a Call from name, value pairs: C("note", "read", "path", p).
func C(verb, op string, pairs ...string) Call {
	c := Call{Verb: verb, Op: op}
	for i := 0; i+1 < len(pairs); i += 2 {
		c.Args = append(c.Args, Arg{Name: pairs[i], Value: pairs[i+1]})
	}
	return c
}

// String renders the call. A value is quoted only when it has to be, so the
// common case stays easy to read.
func (c Call) String() string {
	var b strings.Builder
	b.WriteString(c.Verb)
	if c.Op != "" {
		b.WriteString(" op=")
		b.WriteString(c.Op)
	}
	for _, a := range c.Args {
		b.WriteByte(' ')
		b.WriteString(a.Name)
		b.WriteByte('=')
		b.WriteString(quote(a.Value))
	}
	return b.String()
}

// Arguments returns the call as the argument object a bot would send.
func (c Call) Arguments() map[string]string {
	m := make(map[string]string, len(c.Args)+1)
	if c.Op != "" {
		m["op"] = c.Op
	}
	for _, a := range c.Args {
		m[a.Name] = a.Value
	}
	return m
}

// quote writes a value for a call line. A list or object is written as
// the JSON a bot sends, not as a quoted string of escaped JSON: a bot read
// edits="[{\"old\": …}]" as a string to send. A list whose elements end
// in a bare … (more like these) is the same list: a take of three items
// printed items=[…] and a take of four printed it escaped in quotes, because the fourth became ,… and failed json.Valid.
func quote(v string) string {
	if v == "" {
		return `""`
	}
	if (v[0] == '[' || v[0] == '{') && !strings.ContainsAny(v, "\n\r") && json.Valid(placeholdersAsNull(v)) {
		return v
	}
	for _, r := range v {
		if r == ' ' || r == '"' || r == '=' || r == '·' || r < 0x20 {
			return strconv.Quote(v)
		}
	}
	return v
}

// placeholdersAsNull is v with each … outside a JSON string read as null,
// so a list shape such as [{"id":1},…] or […] checks as the JSON it stands
// for. A … inside a string is left alone: it is already valid there.
func placeholdersAsNull(v string) []byte {
	var b strings.Builder
	inString, escaped := false, false
	for _, r := range v {
		switch {
		case inString && escaped:
			escaped = false
		case inString && r == '\\':
			escaped = true
		case r == '"':
			inString = !inString
		case !inString && string(r) == Placeholder:
			b.WriteString("null")
			continue
		}
		b.WriteRune(r)
	}
	return []byte(b.String())
}

// Placeholder is the mark for a value the bot must supply; a value written
// <like this> is one too. A call holding either is a shape, not a call
// that can be sent as it is, and is shown apart.
const Placeholder = "…"

// fillHint follows every shape, saying what to replace.
const fillHint = "  (replace each … or <…> first)"

// Shape reports whether any value of the call is still to be filled in.
func (c Call) Shape() bool {
	for _, a := range c.Args {
		v := a.Value
		if strings.Contains(v, Placeholder) || strings.HasPrefix(v, "<") && strings.HasSuffix(v, ">") {
			return true
		}
	}
	return false
}

// splitCalls separates the calls that can be sent as they are from the
// shapes, keeping order within each.
func splitCalls(calls []Call) (ready, shapes []Call) {
	for _, c := range calls {
		if c.Shape() {
			shapes = append(shapes, c)
		} else {
			ready = append(ready, c)
		}
	}
	return ready, shapes
}

// joinCalls renders calls on one line, separated the way the status block
// separates them.
func joinCalls(calls []Call) string {
	parts := make([]string, len(calls))
	for i, c := range calls {
		parts[i] = c.String()
	}
	return strings.Join(parts, " · ")
}
