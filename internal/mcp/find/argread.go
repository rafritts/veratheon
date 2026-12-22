package find

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/search"
)

// queryArg is q, which a bot may send as a number (q=1042).
func queryArg(args verb.Args) (string, error) {
	switch v := args["q"].(type) {
	case nil:
		return "", nil
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), nil
	case int:
		return strconv.Itoa(v), nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case string:
		// A control character (NUL above all) ends a string inside SQLite's
		// MATCH parser; it is never part of a word.
		v = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, v)
		return strings.Join(strings.Fields(v), " "), nil
	}
	return "", obs.E(obs.BadRequest, "argument q must be words", nil)
}

// readKinds reads kind: one kind, a plural, or several split by commas or
// spaces.
func readKinds(s string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ',' || r == ' ' || r == '|' }) {
		k := w
		if mapped, ok := kindWords[k]; ok {
			k = mapped
		} else if !known(k) && strings.HasSuffix(k, "s") {
			k = strings.TrimSuffix(k, "s")
			if mapped, ok := kindWords[k]; ok {
				k = mapped
			}
		}
		if !known(k) {
			return nil, obs.E(obs.BadRequest, "argument kind must be note, convention, doc, table, row, pointer, bot, guest, group, comment, desk, issue or item (several may be sent, split by commas)", nil)
		}
		out[k] = true
	}
	return out, nil
}

func known(k string) bool {
	for _, x := range allKinds {
		if x == k {
			return true
		}
	}
	return false
}

// readIn reads in=: where in an item the words must be.
func readIn(args verb.Args) ([]string, error) {
	vals, err := stringsArg(args, "in")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, v := range vals {
		switch v = strings.ToLower(v); v {
		case "title", "path", "body", "rows":
			out = append(out, v)
		case "name":
			out = append(out, "path")
		case "text":
			out = append(out, "body")
		case "row":
			out = append(out, "rows")
		default:
			return nil, obs.E(obs.BadRequest, "argument in must be title, path, body or rows (several may be sent)", nil)
		}
	}
	return out, nil
}

// readTerms reads any= or not=: a list of words or phrases, or one as a
// string.
func readTerms(args verb.Args, name string) ([]search.Term, error) {
	vals, err := stringsArg(args, name)
	if err != nil {
		return nil, err
	}
	var out []search.Term
	for _, v := range vals {
		t, ok := search.ReadTerm(v)
		if !ok {
			return nil, obs.Ef(obs.BadRequest, nil, "argument %s holds an item with no letters or digits", name)
		}
		out = append(out, t)
	}
	if len(out) > limits.SearchWords {
		return nil, obs.Ef(obs.BadRequest, nil, "argument %s holds more than %d items", name, limits.SearchWords)
	}
	return out, nil
}

// stringsArg is a list of strings, or one string split at commas.
func stringsArg(args verb.Args, name string) ([]string, error) {
	var out []string
	switch v := args[name].(type) {
	case nil:
	case string:
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	case []any:
		for _, x := range v {
			s, ok := x.(string)
			if !ok {
				return nil, obs.Ef(obs.BadRequest, nil, "argument %s must be a list of strings", name)
			}
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	default:
		return nil, obs.Ef(obs.BadRequest, nil, "argument %s must be a list of strings", name)
	}
	return out, nil
}

func readChanged(args verb.Args) (string, error) {
	if _, ok := args["changed"]; !ok {
		return "", nil
	}
	b, err := args.Bool("changed")
	if err != nil {
		return "", obs.E(obs.BadRequest, "argument changed must be true (changed since first written) or false (never changed)", nil)
	}
	if b {
		return "yes", nil
	}
	return "no", nil
}

// readFolders reads under=: folders, as a list or split at commas; one
// written -archive/ is a folder no hit lies under.
func readFolders(args verb.Args) (in, out []string, err error) {
	vals, err := stringsArg(args, "under")
	if err != nil {
		return nil, nil, err
	}
	for _, v := range vals {
		v = strings.TrimSpace(v)
		not := strings.HasPrefix(v, "-")
		f, err := itempath.CleanFolder("under", strings.TrimPrefix(strings.TrimPrefix(v, "-"), "#"))
		if err != nil {
			return nil, nil, err
		}
		switch {
		case f == "":
		case not:
			out = append(out, f)
		default:
			in = append(in, f)
		}
	}
	return in, out, nil
}

// versions is versions=: how many versions a hit has, as >5, >=5, <3,
// <=3 or 4.
type versions struct {
	op string // "", ">", ">=", "<", "<=", "="
	n  int
}

func (v versions) holds(n int) bool {
	switch v.op {
	case ">":
		return n > v.n
	case ">=":
		return n >= v.n
	case "<":
		return n < v.n
	case "<=":
		return n <= v.n
	case "=":
		return n == v.n
	}
	return true
}

func (v versions) String() string {
	if v.op == "=" {
		return strconv.Itoa(v.n)
	}
	return v.op + strconv.Itoa(v.n)
}

func readVersions(args verb.Args) (versions, error) {
	var s string
	switch x := args["versions"].(type) {
	case nil:
		return versions{}, nil
	case float64:
		s = strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		s = strconv.Itoa(x)
	case string:
		s = strings.ReplaceAll(x, " ", "")
	}
	v := versions{op: "="}
	for _, op := range []string{">=", "<=", ">", "<", "="} {
		if rest, ok := strings.CutPrefix(s, op); ok {
			v.op, s = op, rest
			break
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return versions{}, obs.E(obs.BadRequest, "argument versions is a count of versions: >5, >=5, <3 or 4", nil)
	}
	v.n = n
	return v, nil
}

func readShow(args verb.Args) (string, error) {
	s, err := args.String("show")
	if err != nil {
		return "", err
	}
	switch s = strings.ToLower(strings.TrimSpace(s)); s {
	case "", showPaths, showLines, showFull:
		return s, nil
	case "path", "titles", "brief":
		return showPaths, nil
	case "line", "compact":
		return showLines, nil
	}
	return "", obs.E(obs.BadRequest, "argument show must be paths, lines or full", nil)
}
