package batch

import (
	"strconv"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/server"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// step is one built step, or the refusal that stopped it being built.
type step struct {
	server.Step
	label   string // "note op=write" or, before the op is known, what was sent
	refusal *answer.Answer
}

// step builds one step through the door. What a batch cannot carry is
// refused here: a batch, a confirmation (a risky change takes its own two
// calls), and a step that changes nothing.
func (b *batcher) step(raw map[string]any) step {
	name, _ := raw["verb"].(string)
	op, _ := raw["op"].(string)
	s := step{label: name + " op=" + op}
	if op == "" {
		s.label = name
	}
	refuse := func(why string) step {
		s.refusal = &answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Why: why}}
		return s
	}
	switch {
	case name == Name:
		return refuse("A batch cannot contain a batch; put its steps in this one.")
	case raw["confirm"] != nil:
		return refuse("A step may not carry confirm: a risky change takes two calls of its own, the preview and the confirmation. Send it on its own.")
	}
	built, refusal := server.BuildStep(b.verbs, raw)
	if refusal != nil {
		s.refusal = refusal
		return s
	}
	s.Step = built
	s.label = built.Verb + " op=" + built.Op
	if !built.Mutates {
		return refuse(s.label + " changes nothing, so it is not a step; a batch is for changes. Send reads on their own.")
	}
	return s
}

func itoa(n int) string { return strconv.Itoa(n) }
