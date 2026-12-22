package watch

import (
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// needs is the Grant a call needs: the level, and which argument names
// what it is on.
type needs struct {
	level grants.Level
	arg   string
	kind  grants.TargetKind
}

// callNeeds are the calls whose Grant op=can works out from the call alone.
// Calls gated by rank are judged from the op's declared rank instead.
var callNeeds = map[string]needs{
	"note read":       {grants.Read, "path", grants.KindItem},
	"note status":     {grants.Read, "path", grants.KindItem},
	"note history":    {grants.Read, "path", grants.KindItem},
	"note diff":       {grants.Read, "path", grants.KindItem},
	"note write":      {grants.Write, "path", grants.KindItem},
	"note edit":       {grants.Write, "path", grants.KindItem},
	"note restore":    {grants.Write, "path", grants.KindItem},
	"note undo":       {grants.Write, "path", grants.KindItem},
	"note move":       {grants.Manage, "path", grants.KindItem},
	"note remove":     {grants.Manage, "path", grants.KindItem},
	"note list":       {grants.Read, "folder", grants.KindFolder},
	"look ":           {grants.Read, "at", grants.KindItem},
	"record describe": {grants.Read, "table", grants.KindTable},
	"record status":   {grants.Read, "table", grants.KindTable},
}

// open are calls any bot may make; what they show is limited by Grants.
var open = map[string]string{
	"desk file":      "anyone may file at the desk",
	"desk list":      "anyone may list the desk; a working bot sees its own requests",
	"look resolve":   "anyone may resolve a reference; what it shows is limited by Grants",
	"enter briefing": "anyone may read their own briefing",
	"enter guide":    "anyone may read the guide for their rank",
	"watch can":      "anyone may ask watch op=can about itself",
}

func readQuestion(args verb.Args, others []verb.Verb) (question, error) {
	var q question
	var err error
	if q.bot, err = botName(args, "bot"); err != nil {
		return q, err
	}
	call, err := args.Need("call")
	if err != nil {
		return q, obs.E(obs.BadRequest, `argument call is required: a call such as "note op=write path=ops/x", or a level and a place such as "write ops/x"`, nil)
	}
	call = strings.TrimSpace(call)
	first, rest, _ := strings.Cut(call, " ")
	if l, ok := grants.ParseLevel(strings.ToLower(first)); ok {
		rest = strings.TrimSpace(rest)
		rest = strings.TrimSpace(strings.TrimPrefix(rest, "on "))
		if rest == "" {
			return q, obs.E(obs.BadRequest, `argument call names a level but no place: "write ops/x"`, nil)
		}
		q.level, q.target = l, targetArg(rest)
		q.call = l.String() + " on " + q.target.Askable()
		if q.target.Kind == grants.KindItem {
			q.call = l.String() + " " + q.target.Name
		}
		return q, nil
	}
	out, err := fromCall(call, others)
	out.bot = q.bot
	return out, err
}

// targetArg reads a place: "table x", "area x", a folder ending in "/",
// or a note path.
func targetArg(s string) grants.Target {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	switch {
	case strings.HasPrefix(s, "table "):
		return grants.Table(strings.TrimSpace(s[len("table "):]))
	case strings.HasPrefix(s, "area "):
		return grants.Area(strings.TrimSpace(s[len("area "):]))
	case strings.HasSuffix(s, "/"):
		return grants.Folder(s)
	}
	return grants.Item(s)
}

func fromCall(call string, others []verb.Verb) (question, error) {
	q := question{call: call}
	name, op, cargs, ok := splitCall(call)
	if !ok {
		return q, obs.E(obs.BadRequest, `argument call must be written as a call is: verb op=<op> name=value …`, nil)
	}
	var v verb.Verb
	found := name == "watch" || name == "enter"
	for _, o := range others {
		if o.Name == name {
			v, found = o, true
		}
	}
	if !found {
		return q, obs.E(obs.BadRequest, "argument call names a verb that does not exist", nil)
	}
	if v.Name != "" {
		o, ok := v.Find(op)
		if !ok {
			return q, obs.E(obs.BadRequest, "argument call names an op its verb does not have", nil)
		}
		op = o.Name
		if o.Rank != "" {
			q.rank = o.Rank
			return q, nil
		}
	}
	key := name + " " + op
	if s, ok := open[key]; ok {
		q.open = s
		return q, nil
	}
	if name == "watch" {
		q.rank = rank
		return q, nil
	}
	n, ok := callNeeds[key]
	if !ok {
		return q, obs.E(obs.BadRequest, "watch op=can works out the Grant for note, look and record table calls, and the rank for any op gated by rank; for this call send the level and the place instead, such as call=\"write ops/x\"", nil)
	}
	target := strings.TrimSpace(cargs[n.arg])
	switch {
	case target == "" && key == "note write":
		q.open = "a note written without a path lands in the bot's home folder, which it always manages"
		return q, nil
	case target == "" && key == "note list":
		q.open = "a listing shows only what the bot can read; it is never refused"
		return q, nil
	case target == "" && key == "look ":
		q.open = "look with no target shows the workspace as the bot can see it"
		return q, nil
	case target == "":
		return q, obs.Ef(obs.BadRequest, nil, "argument call has no %s= to judge", n.arg)
	case strings.HasPrefix(target, "@"):
		q.open = "looking at a bot or a group needs no Grant"
		return q, nil
	}
	q.level = n.level
	switch n.kind {
	case grants.KindTable:
		q.target = grants.Table(target)
	case grants.KindFolder:
		q.target = grants.Folder(target)
	default:
		q.target = targetArg(target)
	}
	return q, nil
}

// splitCall reads "verb op=x name=value name=\"quoted value\"".
func splitCall(s string) (name, op string, args map[string]string, ok bool) {
	name, rest, _ := strings.Cut(strings.TrimSpace(s), " ")
	if name == "" || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz_") != "" {
		return "", "", nil, false
	}
	args = map[string]string{}
	for rest = strings.TrimSpace(rest); rest != ""; rest = strings.TrimSpace(rest) {
		key, after, found := strings.Cut(rest, "=")
		if !found || key == "" || strings.ContainsAny(key, " ") {
			return "", "", nil, false
		}
		var value string
		if strings.HasPrefix(after, `"`) {
			qv, err := strconv.QuotedPrefix(after)
			if err != nil {
				return "", "", nil, false
			}
			value, _ = strconv.Unquote(qv)
			rest = after[len(qv):]
		} else {
			value, rest, _ = strings.Cut(after, " ")
		}
		args[key] = value
	}
	return name, args["op"], args, true
}
