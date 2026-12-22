package queue

import (
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// finishing is one item a finish call finishes.
type finishing struct {
	id     int64
	result string
	passes []passing
}

// passing is one new item a finish passes on. With no payload of its own
// it carries the finished item's.
type passing struct {
	queue string
	item  newItem
	own   bool // a payload was given
}

// readFinishing reads the finish call's items: id=, result=, pass= and
// payload= for one, or items=[{id, result, pass, payload}] for several.
// Beside items=, result=, pass= and payload= are the default of every
// item that does not say its own; an item's "pass":null or "pass":"" is
// not passed on.
func readFinishing(args verb.Args) ([]finishing, error) {
	list, err := objects(args, "items")
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		if !args.Has("id") {
			return nil, obs.E(obs.BadRequest, "argument id is required (or items=[…]): the item you finished", nil)
		}
		id, err := idArg(args)
		if err != nil {
			return nil, err
		}
		f, err := readOne("", id, args)
		if err != nil {
			return nil, err
		}
		return []finishing{f}, nil
	}
	if args.Has("id") {
		return nil, obs.E(obs.BadRequest, "argument items is sent instead of id, not with it: put each id in its item", nil)
	}
	if len(list) > limits.ItemsPerFinish {
		return nil, obs.Ef(obs.TooLarge, nil, "argument items holds more than %d items", limits.ItemsPerFinish)
	}
	seen := map[int64]bool{}
	var out []finishing
	for k, m := range list {
		id, err := idOf(m["id"])
		if err != nil {
			return nil, obs.Ef(obs.BadRequest, nil, "argument items item %d: id must be an item such as 482", k+1)
		}
		if seen[id] {
			return nil, obs.Ef(obs.BadRequest, nil, "argument items item %d: the same item twice", k+1)
		}
		seen[id] = true
		f, err := readOne("items", id, withDefaults(m, args))
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// withDefaults is one item of items=[…] with the call's own result=,
// pass= and payload= filled in where the item does not name them. An item
// that names pass, even as null, keeps its own.
func withDefaults(m map[string]any, args verb.Args) map[string]any {
	out := make(map[string]any, len(m)+3)
	for k, v := range m {
		out[k] = v
	}
	for _, k := range []string{"result", "pass", "payload"} {
		if _, own := m[k]; !own && args.Has(k) {
			out[k] = args[k]
		}
	}
	return out
}

func readOne(arg string, id int64, m map[string]any) (finishing, error) {
	name := func(f string) string {
		if arg == "" {
			return f
		}
		return arg + " item " + f
	}
	raw, err := stringish(name("result"), m["result"])
	if err != nil {
		return finishing{}, err
	}
	result, err := text(name("result"), strings.TrimSpace(raw), limits.ItemResultBytes, false)
	if err != nil {
		return finishing{}, err
	}
	if result == "" {
		return finishing{}, obs.Ef(obs.BadRequest, nil, "argument %s is required: say what was done, so the next bot and the human can see it", name("result"))
	}
	f := finishing{id: id, result: result}
	if f.passes, err = readPasses(name("pass"), m["pass"]); err != nil {
		return finishing{}, err
	}
	if _, has := m["payload"]; has {
		if len(f.passes) == 0 && arg == "" {
			return finishing{}, obs.E(obs.BadRequest, "argument payload goes with pass=: it is the payload of the item passed on", nil)
		}
		raw, err := stringish(name("payload"), m["payload"])
		if err != nil {
			return finishing{}, err
		}
		payload, err := text(name("payload"), raw, limits.ItemPayloadBytes, false)
		if err != nil {
			return finishing{}, err
		}
		for k := range f.passes {
			if !f.passes[k].own {
				f.passes[k].item.Payload, f.passes[k].own = payload, true
			}
		}
	}
	return f, nil
}

// readPasses reads pass=: a queue's name, {queue, payload, title, key,
// not_before}, or a list of either, for fan-out.
func readPasses(arg string, v any) ([]passing, error) {
	if v == nil || v == "" {
		return nil, nil
	}
	list, isList := v.([]any)
	if !isList {
		list = []any{v}
	}
	if len(list) > limits.PassItems {
		return nil, obs.Ef(obs.TooLarge, nil, "argument %s holds more than %d items", arg, limits.PassItems)
	}
	var out []passing
	for k, x := range list {
		switch p := x.(type) {
		case string:
			q, err := CheckName(arg, p)
			if err != nil {
				return nil, err
			}
			out = append(out, passing{queue: q})
		case map[string]any:
			qs, _ := p["queue"].(string)
			q, err := CheckName(arg+" queue", qs)
			if err != nil {
				return nil, err
			}
			in, err := readNew(arg, k, p)
			if err != nil {
				return nil, err
			}
			_, own := p["payload"]
			out = append(out, passing{queue: q, item: in, own: own})
		default:
			return nil, obs.Ef(obs.BadRequest, nil, "argument %s must be a queue's name or {\"queue\":…, \"payload\":…}", arg)
		}
	}
	return out, nil
}
