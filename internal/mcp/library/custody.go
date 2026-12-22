package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var custodyOp = verb.Op{
	Name:    "custody",
	Summary: "Make a bot the custodian of a folder or a table: the one who answers for it, with manage on it. to=none names nobody, so the librarian answers (the Chief of Staff while there is none).",
	Args: []verb.Arg{
		{Name: "on", Type: verb.String, Required: true, Summary: `A folder/, "table <name>" or "area <name>".`},
		{Name: "to", Type: verb.String, Required: true, Summary: "The custodian: @finance-bot, or none."},
	},
	Mutates: true,
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		s, err := args.Need("on")
		if err != nil {
			return verb.Work{}, err
		}
		on, err := grants.ParseOn("on", s)
		if err != nil {
			return verb.Work{}, err
		}
		to, err := args.Need("to")
		if err != nil {
			return verb.Work{}, err
		}
		to = strings.TrimSpace(to)
		if to != "none" {
			if to, err = whoArg(to); err != nil {
				return verb.Work{}, obs.E(obs.BadRequest, "argument to must name a bot, such as @finance-bot, or be none", nil)
			}
		}
		return verb.Work{Target: on.String(), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return assignCustody(ctx, tx, on, to)
		}}, nil
	},
}

func assignCustody(ctx context.Context, tx *workspace.Tx, on grants.On, to string) (answer.Answer, error) {
	on, err := grants.Resolve(ctx, tx.Conn, on)
	if obs.CodeOf(err) == obs.NotFound {
		fix := answer.C("look", "")
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Why: "There is no " + describeOn(on) + ".", Fix: &fix}}, nil
	}
	if err != nil {
		return answer.Answer{}, err
	}
	kind, target := "folder", on.Name
	switch on.Kind {
	case "table":
		kind = "table"
	case "area":
		a, err := store.AreaByName(ctx, tx.Conn, on.Name)
		if err != nil {
			return answer.Answer{}, err
		}
		target = a.Folder
	}
	if kind == "folder" && strings.HasPrefix(target, "library/") {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest,
			Why: "library/ has no custodian: the Chief of Staff and the librarian answer for the Conventions together."}}, nil
	}
	newID, newName := "", ""
	if to != "none" {
		w, ref, err := findWho(ctx, tx, to, false)
		if err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, err
		}
		newID, newName = w.bot.ID, w.bot.Name
	}
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	var prev store.Custody
	var found bool
	if kind == "table" {
		prev, found, err = store.CustodyOfTable(ctx, tx.Conn, target)
	} else {
		prev, found, err = store.CustodyOfPath(ctx, tx.Conn, target)
	}
	if err != nil {
		return answer.Answer{}, err
	}
	nobody := people.Custodian(tx, "")
	toWord := "@" + newName
	if newID == "" {
		toWord = "none"
	}
	prevName, undoTo := nobody, "none"
	if found && prev.Custodian != "" {
		prevName, undoTo = people.Name(prev.Custodian), "@"+people.Name(prev.Custodian)
	}
	inherited := found && prev.Target != target
	what := target
	if kind == "table" {
		what = "table " + target
	}
	// A custodian set to who already answers for it changes nothing, and
	// is neither written nor logged as a change of structure.
	if prevID := prev.Custodian; prevID == newID {
		changed := "nothing: @" + newName + " already answers for " + what
		if newID == "" {
			changed = "nothing: " + what + " already names no custodian (answering for it: " + nobody + ")"
		}
		st := &answer.Status{
			Did:     fmt.Sprintf("library custody  %s to %s", what, toWord),
			Where:   what,
			Changed: changed,
			NoUndo:  "nothing to undo: nothing changed",
		}
		return finish(tx, st, "", answer.C("library", "view", "on", on.String())), nil
	}
	if err := store.SetCustodian(ctx, tx.Conn, kind, target, newID, tx.Now); err != nil {
		return answer.Answer{}, err
	}
	if err := recordStructure(ctx, tx, store.StructCustody, kind+" "+target, structName(prev.Custodian, prevName), structName(newID, newName)); err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	if inherited {
		checks.Add("before", fmt.Sprintf("no row of its own: %s answered for it through %s", prevName, prev.Target))
	} else {
		checks.Add("before", prevName+" answered for it")
	}
	checks.Add("Grants", "unchanged: custody gives manage on it by itself")
	if kind == "folder" {
		n, err := itemsUnder(ctx, tx, grants.On{Kind: "folder", Name: target})
		if err != nil {
			return answer.Answer{}, err
		}
		checks.Add("items", fmt.Sprintf("%d notes under it, unless a folder below has a custodian of its own", n))
	}
	undo := answer.C("library", "custody", "on", on.String(), "to", undoTo)
	st := &answer.Status{
		Did:     fmt.Sprintf("library custody  %s to %s", what, toWord),
		Where:   what,
		Changed: fmt.Sprintf("custodian of %s: %s → %s", what, custodianWords(prev.Custodian, prevName, nobody), custodianWords(newID, newName, nobody)),
		Checked: checks,
		Undo:    &undo,
	}
	return finish(tx, st, "", answer.C("library", "view", "on", on.String())), nil
}

// custodianWords names a custodian in a change line: a named bot as @name,
// and none as whoever then answers, so "librarian → librarian" can never
// be printed for a bot named librarian taking custody.
func custodianWords(id, name, nobody string) string {
	if id == "" {
		return "nobody named: " + nobody
	}
	return "@" + name
}

// structName is a custodian as the structure history keeps it: the name,
// or "nobody named", which stays true whoever stands in later.
func structName(id, name string) string {
	if id == "" {
		return "nobody named"
	}
	return name
}
