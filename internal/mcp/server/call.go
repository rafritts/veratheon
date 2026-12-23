package server

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

const (
	helpOp    = "help"
	helpAbout = "about"
	notACode  = "That is not a one-time code. A code is eight letters and digits, like A2B3-C4D5; send it exactly as you were given it."
)

// universals are the arguments every workspace op takes.
type universals struct {
	pat       string
	requestID string
	dryRun    bool
	why       string
}

func isUniversal(name string) bool {
	for _, a := range verb.Universal {
		if a.Name == name {
			return true
		}
	}
	return false
}

func universal(raw map[string]any) (universals, error) {
	a := verb.Args(raw)
	var u universals
	var err error
	if u.pat, err = a.String("pat"); err != nil {
		return u, err
	}
	if u.requestID, err = a.String("request_id"); err != nil {
		return u, err
	}
	if u.dryRun, err = a.Bool("dry_run"); err != nil {
		return u, err
	}
	u.why, err = a.String("why")
	return u, err
}

var patShape = regexp.MustCompile(`vth_pat_[A-Za-z0-9_]*`)

// scrub removes anything shaped like a PAT from text a bot sent that is
// about to be echoed or logged: an op name, an argument name.
func scrub(s string) string {
	if !identity.LooksLikePAT(s) {
		return s
	}
	return patShape.ReplaceAllString(s, "vth_pat_…")
}

func opNames(v verb.Verb) []string {
	out := make([]string, len(v.Ops))
	for i, o := range v.Ops {
		out[i] = o.Name
	}
	return out
}

// refuse makes a refusal answer and returns err as the cause to log.
func refuse(err error, why string, fix *answer.Call) (answer.Answer, error) {
	r := answer.Refuse(err)
	r.Why, r.Fix = why, fix
	return answer.Answer{Refusal: r}, err
}

func unknownOp(v verb.Verb, name string) (answer.Answer, error) {
	ops := opNames(v)
	why := fmt.Sprintf("%s has no op %q. Its ops are: %s.", v.Name, scrub(name), strings.Join(ops, ", "))
	if name == "" {
		why = fmt.Sprintf("%s needs an op. Its ops are: %s.", v.Name, strings.Join(ops, ", "))
	}
	a, err := refuse(obs.E(obs.BadRequest, "unknown op", nil), why, &answer.Call{Verb: v.Name, Op: helpOp})
	if name != "" {
		a.Refusal.Closest = closest(name, ops)
	}
	return a, err
}

func unknownArgs(v verb.Verb, op verb.Op, raw map[string]any, unknown []string, others map[string]verb.Verb) (answer.Answer, error) {
	sort.Strings(unknown)
	if a, err, ok := otherVerbArg(v, op, raw, unknown, others); ok {
		return a, err
	}
	if op.Unknown != nil {
		if why, fix, ok := op.Unknown(raw, unknown); ok {
			return refuse(obs.E(obs.BadRequest, "unknown arguments", nil), why, &fix)
		}
	}
	ex := fixFromCall(v, op, raw, unknown, "")
	declared := make([]string, 0, len(op.Args)+len(verb.Universal))
	for _, a := range op.Args {
		declared = append(declared, a.Name)
	}
	var near []string
	seen := map[string]bool{}
	for i, u := range unknown {
		unknown[i] = scrub(u)
		for _, c := range closest(u, declared) {
			if !seen[c] {
				seen[c] = true
				near = append(near, c)
			}
		}
	}
	takes := "no arguments of its own"
	if len(op.Args) > 0 {
		takes = strings.Join(declared, ", ")
	}
	why := fmt.Sprintf("%s op=%s does not take %s. It takes %s. Nothing was done.",
		v.Name, op.Name, quoteList(unknown), takes)
	a, err := refuse(obs.E(obs.BadRequest, "unknown arguments", nil), why, &ex)
	a.Refusal.Closest = near
	return a, err
}

func quoteList(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = fmt.Sprintf("%q", n)
	}
	return strings.Join(q, ", ")
}

// badArgument turns a Build error, whose message names the argument and
// never its value, into a refusal that shows the caller's own call with
// that argument's value replaced.
func badArgument(v verb.Verb, op verb.Op, raw map[string]any, err error) (answer.Answer, error) {
	why, bad := "", ""
	var e *obs.Error
	if errors.As(err, &e) && e.Code == obs.BadRequest && e.Msg != "" {
		why = strings.ToUpper(e.Msg[:1]) + e.Msg[1:] + "."
		bad = badName(e.Msg)
	}
	if fix, ok := answer.Redirected(err); ok {
		return refuse(err, why, &fix)
	}
	ex := fixFromCall(v, op, raw, nil, bad)
	return refuse(err, why, &ex)
}
