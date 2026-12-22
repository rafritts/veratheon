package desk

import (
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// A request is shown as d<number>, so it cannot be mistaken for a version
// or a count. The number alone is accepted too.

// Ref is how a request is shown and named in calls.
func Ref(id int64) string { return "d" + strconv.FormatInt(id, 10) }

// ParseRef reads d12 or 12.
func ParseRef(s string) (int64, error) {
	s = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "d")
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, obs.E(obs.BadRequest, "argument id must be a desk request such as d12", nil)
	}
	return n, nil
}

func idArg(args verb.Args) (int64, error) {
	if v, ok := args["id"].(float64); ok {
		return ParseRef(strconv.FormatInt(int64(v), 10))
	}
	s, err := args.Need("id")
	if err != nil {
		return 0, err
	}
	return ParseRef(s)
}
