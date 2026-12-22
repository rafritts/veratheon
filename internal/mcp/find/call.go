package find

import (
	"encoding/json"
	"strconv"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// argOrder is the order a search's arguments are written in the calls an
// answer offers.
var argOrder = []string{"q", "kind", "area", "under", "table", "author", "since", "before", "in", "any", "not", "changed", "current", "versions", "show", "sort", "limit", "from"}

// callPairs is the call as sent, as name, value pairs in argOrder.
func callPairs(args verb.Args) []string {
	var out []string
	for _, name := range argOrder {
		v, ok := args[name]
		if !ok || v == nil {
			continue
		}
		var s string
		switch x := v.(type) {
		case string:
			s = x
		case float64:
			s = strconv.FormatFloat(x, 'f', -1, 64)
		case bool:
			s = strconv.FormatBool(x)
		default:
			b, err := json.Marshal(x)
			if err != nil {
				continue
			}
			s = string(b)
		}
		if s == "" {
			continue
		}
		out = append(out, name, s)
	}
	return out
}

// call is this search again with one argument set; "" removes it. More
// pairs may follow.
func (r request) call(name, value string, more ...string) answer.Call {
	set := map[string]string{name: value}
	for i := 0; i+1 < len(more); i += 2 {
		set[more[i]] = more[i+1]
	}
	cur := map[string]string{}
	for i := 0; i+1 < len(r.pairs); i += 2 {
		cur[r.pairs[i]] = r.pairs[i+1]
	}
	for k, v := range set {
		cur[k] = v
	}
	var pairs []string
	for _, k := range argOrder {
		if v := cur[k]; v != "" {
			pairs = append(pairs, k, v)
		}
	}
	return answer.C("find", "", pairs...)
}
