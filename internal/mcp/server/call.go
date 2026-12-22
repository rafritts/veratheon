package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// tool is the handler for one verb: one obs call per tool call, always
// answered with text, a refusal marked isError.
func (s *Server) tool(v verb.Verb) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, decodeErr := decodeArgs(req.Params.Arguments)
		rid, _ := args["request_id"].(string)
		ctx, call := obs.Begin(ctx, "mcp", rid)
		call.Verb = v.Name

		var header http.Header
		if req.Extra != nil {
			header = req.Extra.Header
		}
		var a answer.Answer
		var cause error
		if decodeErr != nil {
			a, cause = refuse(decodeErr, "The arguments must be a JSON object of names and values.", &answer.Call{Verb: v.Name, Op: helpOp})
		} else {
			a, cause = s.serve(ctx, v, args, header, rid)
		}
		text := a.Render()
		call.SetAnswerBytes(len(text))
		if cause == nil {
			// The answer came from the Doer, which has reported any
			// failure behind it already.
			call.EndWith(ctx, a.Code())
		} else {
			call.End(ctx, cause)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, IsError: a.Refused()}, nil
	}
}

func decodeArgs(raw json.RawMessage) (map[string]any, error) {
	args := map[string]any{}
	if len(raw) == 0 || string(raw) == "null" {
		return args, nil
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return map[string]any{}, obs.E(obs.BadRequest, "tool arguments are not a JSON object", err)
	}
	return args, nil
}

// serve takes a call from its arguments to an answer. Everything that can
// be refused without opening a workspace is refused here, first: the op,
// the argument names and types, the credential's arithmetic. A non-nil
// error is the cause to log with the call.
func (s *Server) serve(ctx context.Context, v verb.Verb, raw map[string]any, header http.Header, rid string) (answer.Answer, error) {
	if s.cfg.Draining() {
		return refuse(obs.E(obs.ShuttingDown, "machine is draining", nil), "", nil)
	}
	opName, ok := raw["op"].(string)
	if _, sent := raw["op"]; sent && !ok {
		return refuse(obs.E(obs.BadRequest, "op is not a string", nil), "The op argument must be a string.", &answer.Call{Verb: v.Name, Op: helpOp})
	}
	setOp := func(name string) {
		if c := obs.CallFrom(ctx); c != nil {
			c.Op = name
		}
	}
	if opName == helpOp {
		setOp(helpOp)
		return help(v, raw)
	}
	b, refusal, err := build(v, opName, raw, setOp, s.verbs)
	if refusal != nil {
		return *refusal, err
	}
	op, work, u, args := b.op, b.work, b.u, b.args

	var wsID, codeHash string
	var cred workspace.Credential
	if op.Redeems {
		if u.dryRun {
			return refuse(obs.E(obs.BadRequest, "dry run of a redemption", nil),
				"dry_run cannot be used with "+v.Name+" op="+op.Name+": the code would be spent and the PAT thrown away.", nil)
		}
		wsID, codeHash, err = s.redeem(ctx, header, args)
		if err != nil {
			return redeemRefusal(err)
		}
		cred = workspace.Credential{Redeeming: true}
	} else {
		pat, err := s.pat(header, u.pat)
		if err != nil {
			if a, cause := s.failedCredential(ctx, header); a.Refusal != nil {
				return a, cause
			}
			return patRefusal(err)
		}
		if code, bad := s.checkBadPAT(pat.Hash); bad {
			if a, cause := s.failedCredential(ctx, header); a.Refusal != nil {
				return a, cause
			}
			fix := requestCall
			return refuse(obs.E(code, "PAT refused by workspace", nil), "", &fix)
		}
		if a, cause := s.capCalls(ctx, pat); a.Refusal != nil {
			return a, cause
		}
		wsID, cred = pat.WorkspaceID, workspace.Credential{PAT: &pat}
	}

	wop := verb.WorkspaceOp(v, op, work)
	if u.why != "" && wop.Mutates {
		wop.Run = offerDone(wop.Run, u.why)
	}
	now := s.cfg.Now
	if now == nil {
		now = time.Now
	}
	// A call that may wait is run again at the door, never inside the
	// workspace write: between runs it holds no checkout, lock or file,
	// and asks on the read path whether a run would find anything.
	waiter := verb.Waiter{Now: now, Sleep: s.cfg.Sleep, Stopping: s.cfg.Draining}
	var check func(context.Context, workspace.Request) answer.Answer
	if rop, ok := verb.ReadyOp(v, op, work); ok {
		check = func(ctx context.Context, req workspace.Request) answer.Answer { return s.cfg.Service.Do(ctx, req, rop) }
	}
	a := waiter.Run(ctx, work.Wait, workspace.Request{
		WorkspaceID: wsID, Credential: cred, Verb: v.Name, Op: op.Name,
		RequestID: rid, DryRun: u.dryRun, Why: u.why, Target: work.Target, Args: raw,
	}, func(ctx context.Context, req workspace.Request) answer.Answer { return s.cfg.Service.Do(ctx, req, wop) }, check)
	patHash := ""
	if cred.PAT != nil {
		patHash = cred.PAT.Hash
	}
	s.noteFailedCredential(patHash, header, a)
	if codeHash != "" && !a.Refused() {
		// The file took its row of the code under the write lock, so this
		// redemption is the one; marking it used in Supabase only closes
		// the lookup. A failure here must not lose the PAT just issued: a
		// later peek of the code finds it valid, and the file refuses it.
		if err := s.cfg.Redeemer.ConsumeCode(ctx, codeHash); err != nil {
			obs.Fail(ctx, "mark a redeemed one-time code used", err)
		}
	}
	if a.Refusal != nil && a.Refusal.Fix == nil {
		switch a.Refusal.Code {
		case obs.NoCredential, obs.BadCredential, obs.Evicted:
			fix := requestCall
			a.Refusal.Fix = &fix
		case obs.BadRequest:
			if strings.HasPrefix(a.Refusal.Why, "Argument ") {
				fix := fixFromCall(v, op, raw, nil, badName(a.Refusal.Why))
				a.Refusal.Fix = &fix
			}
		}
	}
	return a, nil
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
