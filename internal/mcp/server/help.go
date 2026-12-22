package server

import (
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// helpBudget is the most bytes `<verb> op=help` answers with in full. A
// verb whose full help is longer answers with one line per op instead, and
// `op=help about=<op>` gives that op in full: the bot pays only for the op
// it is about to call.
const helpBudget = 2048

// help is the answer to `<verb> op=help`: every op with its arguments and
// one example call, or, for a verb with many ops, one line per op and the
// call that explains one in full. It is generated from the Verb, like the
// schema.
func help(v verb.Verb, raw map[string]any) (answer.Answer, error) {
	about, _ := raw[helpAbout].(string)
	if about != "" {
		o, ok := v.Find(about)
		if !ok {
			a, err := unknownOp(v, about)
			a.Refusal.Fix = &answer.Call{Verb: v.Name, Op: helpOp}
			return a, err
		}
		var b strings.Builder
		opFull(&b, v, o)
		b.WriteString(universalLine())
		return answer.Answer{Body: b.String(), Next: []answer.Call{example(v, o)}}, nil
	}
	if _, sent := raw[helpAbout]; sent {
		return refuse(obs.E(obs.BadRequest, "about is not an op name", nil),
			"about names one op of "+v.Name+": "+strings.Join(opNames(v), ", ")+".", &answer.Call{Verb: v.Name, Op: helpOp})
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s\n", v.Name, v.Summary)
	for _, o := range v.Ops {
		b.WriteByte('\n')
		opFull(&b, v, o)
	}
	if v.Forms != "" {
		b.WriteString("\n" + v.Forms + "\n")
	}
	b.WriteString(universalLine())
	if b.Len() > helpBudget {
		return helpIndex(v), nil
	}
	next := make([]answer.Call, 0, len(v.Ops))
	for _, o := range v.Ops {
		if len(requiredArgs(o)) == 0 {
			next = append(next, answer.C(v.Name, o.Name))
		}
	}
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// opFull writes one op: its summary, each argument with its type and
// meaning, and an example call.
func opFull(b *strings.Builder, v verb.Verb, o verb.Op) {
	fmt.Fprintf(b, "op=%s  %s%s\n", o.Name, o.Summary, opMarks(o))
	for _, a := range o.Args {
		req := ""
		if a.Required {
			req = ", required"
		}
		fmt.Fprintf(b, "    %-12s %s%s. %s\n", a.Name, a.Type, req, a.Summary)
	}
	fmt.Fprintf(b, "    e.g. %s\n", example(v, o).String())
}

func opMarks(o verb.Op) string {
	s := ""
	if o.Rank != "" {
		s += " (rank " + o.Rank + " or above)"
	}
	if o.Redeems {
		s += " (needs no PAT)"
	}
	return s
}

// helpIndex is one line per op: its name, its arguments (required ones
// first, the rest in brackets) and the first clause of its summary. When
// every ranked op needs the same rank, a star marks them and one line says
// which.
func helpIndex(v verb.Verb) answer.Answer {
	ranks := map[string]bool{}
	for _, o := range v.Ops {
		if o.Rank != "" {
			ranks[o.Rank] = true
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s\n\n", v.Name, v.Summary)
	for _, o := range v.Ops {
		var req, opt []string
		paired := map[string]bool{}
		for _, a := range o.Args {
			if a.Needs != "" && !a.Required {
				paired[a.Needs] = true
			}
		}
		for _, a := range o.Args {
			switch {
			case a.Required:
				req = append(req, a.Name)
			case a.Needs != "":
				opt = append(opt, a.Name+"+"+a.Needs)
			case !paired[a.Name]:
				opt = append(opt, a.Name)
			}
		}
		args := req
		if len(opt) > 0 {
			args = append(args, "["+strings.Join(opt, " ")+"]")
		}
		marks := opMarks(o)
		if o.Rank != "" && len(ranks) == 1 {
			marks = strings.Replace(marks, " (rank "+o.Rank+" or above)", " *", 1)
		}
		fmt.Fprintf(&b, "%s  %s%s\n", strings.Join(append([]string{"op=" + o.Name}, args...), " "), firstClause(o.Summary), marks)
	}
	for r := range ranks {
		if len(ranks) == 1 {
			fmt.Fprintf(&b, "* rank %s or above.\n", r)
		}
	}
	if v.Forms != "" {
		fmt.Fprintf(&b, "\n%s", v.Forms)
	}
	fmt.Fprintf(&b, "\n%s op=help about=<op> gives one op's arguments in full, with an example.", v.Name)
	b.WriteString(universalLine())
	next := make([]answer.Call, 0, 5)
	for _, o := range v.Ops {
		if len(next) == 5 {
			break
		}
		next = append(next, answer.Call{Verb: v.Name, Op: helpOp, Args: []answer.Arg{{Name: helpAbout, Value: o.Name}}})
	}
	return answer.Answer{Body: b.String(), Next: next}
}

func universalLine() string {
	names := make([]string, len(verb.Universal))
	for i, a := range verb.Universal {
		names[i] = a.Name
	}
	return "\nEvery op also takes: " + strings.Join(names, ", ") + "."
}

// firstClause is a summary up to its first full stop, colon or semicolon
// followed by a space, outside parentheses: what the op is, without how.
func firstClause(s string) string {
	depth := 0
	for i := 0; i+1 < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case '.', ':', ';':
			if depth == 0 && s[i+1] == ' ' {
				return s[:i] + "."
			}
		}
	}
	return strings.TrimSuffix(s, ".") + "."
}

// example is the op's example call: complete and valid (verb.Example).
func example(v verb.Verb, o verb.Op) answer.Call { return verb.Example(v, o) }

func requiredArgs(o verb.Op) []verb.Arg {
	var out []verb.Arg
	for _, a := range o.Args {
		if a.Required {
			out = append(out, a)
		}
	}
	return out
}
