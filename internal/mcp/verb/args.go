package verb

import (
	"encoding/json"
	"math"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Args is a call's arguments as they arrived, minus the universal ones.
// The getters return obs.BadRequest errors whose message names the argument
// and never includes its value.
type Args map[string]any

// Has reports whether the argument was sent at all.
func (a Args) Has(name string) bool {
	_, ok := a[name]
	return ok
}

// String returns a string argument, or "" when it was not sent.
func (a Args) String(name string) (string, error) {
	v, ok := a[name]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", obs.Ef(obs.BadRequest, nil, "argument %s must be a string", name)
	}
	return s, nil
}

// Need returns a string argument that must be present and not blank.
func (a Args) Need(name string) (string, error) {
	s, err := a.String(name)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(s) == "" {
		return "", obs.Ef(obs.BadRequest, nil, "argument %s is required", name)
	}
	return s, nil
}

// Int returns an integer argument, or def when it was not sent. Bots send
// numbers as JSON numbers or as digits in a string; both are accepted.
func (a Args) Int(name string, def int) (int, error) {
	v, ok := a[name]
	if !ok || v == nil {
		return def, nil
	}
	bad := obs.Ef(obs.BadRequest, nil, "argument %s must be a whole number", name)
	switch n := v.(type) {
	case float64:
		if n != math.Trunc(n) || math.Abs(n) > 1<<53 {
			return 0, bad
		}
		return int(n), nil
	case int:
		return n, nil
	case int64:
		return int(n), nil
	case string:
		out, neg := 0, false
		s := strings.TrimSpace(n)
		if strings.HasPrefix(s, "-") {
			neg, s = true, s[1:]
		}
		if s == "" || len(s) > 15 {
			return 0, bad
		}
		for _, r := range s {
			if r < '0' || r > '9' {
				return 0, bad
			}
			out = out*10 + int(r-'0')
		}
		if neg {
			out = -out
		}
		return out, nil
	}
	return 0, bad
}

// Bool returns a boolean argument, or false when it was not sent. The
// strings "true" and "false" are accepted, because bots send them.
func (a Args) Bool(name string) (bool, error) {
	v, ok := a[name]
	if !ok || v == nil {
		return false, nil
	}
	switch b := v.(type) {
	case bool:
		return b, nil
	case string:
		switch strings.ToLower(strings.TrimSpace(b)) {
		case "true":
			return true, nil
		case "false", "":
			return false, nil
		}
	}
	return false, obs.Ef(obs.BadRequest, nil, "argument %s must be true or false", name)
}

// List returns a list argument's items, or nil when it was not sent.
func (a Args) List(name string) ([]any, error) {
	v, ok := a[name]
	if !ok || v == nil {
		return nil, nil
	}
	l, ok := v.([]any)
	if !ok {
		return nil, obs.Ef(obs.BadRequest, nil, "argument %s must be a list", name)
	}
	return l, nil
}

// Unalias renames each alias of op that was sent to the argument it
// stands for, unless that argument was sent too: then the alias stays, and
// Unknown names it.
func (a Args) Unalias(op Op) {
	for alias, name := range op.Aliases {
		if v, ok := a[alias]; ok && !a.Has(name) {
			delete(a, alias)
			a[name] = v
		}
	}
}

// Unknown returns the names sent that the op does not declare, so a door
// can tell a bot about a misspelt argument instead of ignoring it.
func (a Args) Unknown(declared []Arg) []string {
	known := map[string]bool{"op": true}
	for _, d := range declared {
		known[d.Name] = true
	}
	for _, d := range Universal {
		known[d.Name] = true
	}
	var out []string
	for name := range a {
		if !known[name] {
			out = append(out, name)
		}
	}
	return out
}

// Lists reads each list argument of declared that arrived as text in
// brackets as the list it stands for: JSON text as JSON, and text that is
// not JSON ([#a, #b], quotes left off) split on its commas, each piece
// trimmed and its surrounding quotes taken off. A bot sent
// sources=[#sales,#queues/outreach/14] and its two sources were kept as
// one piece of text. Only arguments declared List are touched, so a
// string argument whose value happens to be bracketed is left alone;
// text holding an object or a nested list is left for the op to refuse.
func (a Args) Lists(declared []Arg) {
	for _, d := range declared {
		if d.Type != List {
			continue
		}
		s, ok := a[d.Name].(string)
		if !ok {
			continue
		}
		t := strings.TrimSpace(s)
		if len(t) < 2 || t[0] != '[' || t[len(t)-1] != ']' {
			continue
		}
		var l []any
		if json.Unmarshal([]byte(t), &l) == nil {
			a[d.Name] = l
			continue
		}
		inner := t[1 : len(t)-1]
		if strings.ContainsAny(inner, "{}[]") {
			continue
		}
		l = []any{}
		for _, p := range strings.Split(inner, ",") {
			p = strings.TrimSpace(p)
			if len(p) >= 2 && (p[0] == '"' && p[len(p)-1] == '"' || p[0] == '\'' && p[len(p)-1] == '\'') {
				p = strings.TrimSpace(p[1 : len(p)-1])
			}
			if p != "" {
				l = append(l, p)
			}
		}
		a[d.Name] = l
	}
}
