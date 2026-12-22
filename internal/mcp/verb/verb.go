// Package verb is the contract between a verb and the doors that expose it.
//
// A verb package (internal/mcp/note, internal/mcp/look, …) exports one
// Verb value and knows nothing about MCP, HTTP or credentials. A door (the
// MCP server, the human API) owns transport and identity, finds the Verb and
// the Op, calls Build, and hands the result to workspace.Service.Do. The
// tool list, each verb's schema and its op=help text are all generated from
// these values, so what a bot is told can never drift from what the code
// accepts.
package verb

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Verb is one tool.
type Verb struct {
	Name string
	// Summary is the tool's description in the tool list and the first
	// line of op=help. One line: it costs context in every session, and
	// what the ops take is in op=help.
	Summary string
	// Ops are the verb's operations, in the order help lists them.
	Ops []Op
	// Forms, when set, is printed once in op=help, after the ops: how an
	// argument several ops share is written (library's on=, record's
	// request_id), so a verb whose help is an index still shows it
	// without about=<op>.
	Forms string
	// DefaultOp names the op used when a call carries no op argument, for
	// verbs that take a target directly (look, find, feedback). Empty means
	// op is required.
	DefaultOp string
}

// Op is one operation of a verb.
type Op struct {
	Name    string
	Summary string // one line, shown by op=help
	Args    []Arg  // in the order a bot should think about them
	// Mutates decides the path the call takes: a checkout for a change, a
	// plain read otherwise.
	Mutates bool
	// Rank, when set, is the lowest rank that may call the op at all. The
	// door refuses others with obs.RankRequired before Build is called.
	Rank string
	// Redeems marks the one op that is called with a one-time code instead
	// of a PAT (enter op=request). The door redeems the op's code argument
	// in Supabase to learn the workspace, then runs the op with
	// workspace.Credential{Redeeming: true}. Such an op must mutate.
	Redeems bool
	// NotForSupport marks an op veratheon-support may never make, in any
	// workspace, because it hands out access or reaches past the file:
	// making a one-time code, recovering from a retained copy. Gated
	// refuses it with obs.NotForSupport.
	NotForSupport bool
	// Example, when set, is the op's example call as name, value pairs: a
	// complete call that Build accepts, for an op whose required arguments
	// alone do not make a useful call (record op=sql has no required
	// argument, but an example without SQL teaches nothing). Without it
	// the example is the required arguments, each with its Arg.Example.
	Example []string
	// Aliases maps another name bots send for an argument to the
	// argument's own name (record op=sql takes q= as sql=, the name find
	// teaches). An alias is accepted as that argument and never shown: the
	// tool list and help name only the argument.
	Aliases map[string]string
	// Unknown, when set, may answer a call that sent arguments the op does
	// not take with a better place to send them than the op's own
	// argument list: look at=#table limit=30 is pointed at record op=sql.
	// ok is false to give the ordinary refusal.
	Unknown func(args Args, unknown []string) (why string, fix answer.Call, ok bool)
	// Build checks the arguments and returns the work. It must not touch
	// the workspace: it runs before any file is opened. An argument error
	// is an obs.BadRequest whose message names the argument.
	Build func(args Args) (Work, error)
}

// Work is what Build returns.
type Work struct {
	// Target is what the call is about, for the audit trail: a path, a
	// table name. Never content.
	Target string
	// Mutates sends this call down the write path although its op is not
	// declared as mutating, for an op whose path depends on its arguments:
	// record op=sql, whose statement may only read or may change data. A
	// door takes the write path when Op.Mutates or Work.Mutates is set.
	Mutates bool
	// Outside marks work that leaves the workspace file alone but writes
	// somewhere else, or hands out the means to: feedback op=send stores
	// a report in Supabase; doc op=begin, and record op=sql or op=load
	// given a size, sign an upload address. A caller that may only read
	// (a developer credential) is refused it, as it is refused a change.
	Outside bool
	// WhileArchived and WhileDeleting let this call through an archived
	// workspace, or one whose deletion was requested; see workspace.Op.
	// test/guard keeps the list of who sets them: library op=workspace for
	// the calls that must work then, feedback (WhileArchived: a report to
	// Veratheon changes nothing in the workspace), and enter op=briefing and
	// watch op=overview (WhileDeleting), which say the state first.
	WhileArchived bool
	WhileDeleting bool
	// Wait, when set, is how long a door may keep asking again while Run
	// answers Again (answer.Again): queue op=take wait=. Each run is an
	// ordinary run; see Waiter.
	Wait time.Duration
	// Ready, when set with Wait, is the read-only check a door makes
	// between a waiting call's runs: would Run find anything now, and if
	// not, the soonest moment it may (zero when unknown). It runs on the
	// read path, taking no lock and copying nothing, and writes nothing
	// (workspace.Wait.Check); only when it says yes, or is refused, does
	// the door make an ordinary run. It must answer yes whenever Run would
	// find something, and a refusal may be an error carrying the code.
	Ready func(ctx context.Context, tx *workspace.Tx) (bool, time.Time, error)
	// Run does the work. On the write path it can run more than once on
	// fresh copies of the file; see workspace.Op.
	Run func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error)
	// After, when set, runs once the call Run answered was accepted:
	// workspace.Service.Do runs it, never for a refusal, a dry run or an
	// answer replayed from the log. It is cleanup outside the workspace
	// that may fail without making the answer untrue, such as removing a
	// used upload; it reports its own failures and cannot refuse. The
	// answer is already stored for replay by then, so anything the answer
	// depends on (a one-time code in Supabase) is done inside Run, before
	// it answers.
	After func(ctx context.Context)
}

// Arg describes one argument of an op.
type Arg struct {
	Name     string
	Type     ArgType
	Required bool
	Summary  string // one line; states any limit on length or form
	// Example is a valid value, shown in the op's example call. An
	// argument whose name has a default in exampleValues may leave it
	// empty. A list or object is written as JSON.
	Example string
	// Mend, when set, makes a refused value valid by a mechanical change
	// the caller can see is its own (Sales Metro → sales-metro), for the
	// refusal's fix; ok is false when no such change makes it valid. A fix
	// that blanked a bot's labels to labels=… left the bot to guess what
	// was wrong with them.
	Mend func(v any) (mended string, ok bool)
	// Needs names another argument this one is refused without, so the
	// help index shows the two as one: [title body+based_on status]. A
	// bot read "body based_on" as two optional arguments, sent body
	// alone and was refused.
	Needs string
}

// ArgType is the JSON type a door accepts for an argument.
type ArgType string

const (
	String  ArgType = "string"
	Integer ArgType = "integer"
	Boolean ArgType = "boolean"
	List    ArgType = "array"  // of strings or objects; the op checks its items
	Object  ArgType = "object" // the op checks its fields
)

// Universal are the arguments every op of every verb accepts. A door reads
// them itself and does not pass them to Build. They are in every tool's
// schema, because clients need that, by name and type; the server
// instructions explain them once. See
// ARCHITECTURE.md section 5.
var Universal = []Arg{
	{Name: "pat", Type: String, Summary: "Your PAT, if not in the header."},
	{Name: "request_id", Type: String, Summary: "Retry key."},
	{Name: "dry_run", Type: Boolean, Summary: "Preview only."},
	{Name: "why", Type: String, Summary: "Your reason."},
}

// Find returns the named op.
func (v Verb) Find(op string) (Op, bool) {
	if op == "" {
		op = v.DefaultOp
	}
	for _, o := range v.Ops {
		if o.Name == op {
			return o, true
		}
	}
	return Op{}, false
}
