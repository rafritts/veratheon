package staff

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/codes"
	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

func (s *staff) appointOp() verb.Op {
	return verb.Op{
		Name:    "appoint",
		Summary: "Make a one-time code that makes a librarian, with the message to paste to the bot you choose. replace=true evicts the current librarian in the same call.",
		Args: []verb.Arg{
			{Name: "purpose", Type: verb.String, Summary: "What the librarian should know first: one line, at most 300 bytes."},
			{Name: "grants_answer", Type: verb.String, Summary: "What the human said about how Grants should be handled, in their words; at most 2000 bytes. Passed to the librarian word for word, so it does not ask again."},
			{Name: "needed_now", Type: verb.String, Summary: "What the human needs straight away, in their words; at most 2000 bytes. Passed on the same way."},
			{Name: "replace", Type: verb.Boolean, Summary: "Evict the current librarian now."},
		},
		Mutates:       true,
		NotForSupport: true,
		Rank:          rank,
		Build:         s.buildAppoint,
	}
}

func (s *staff) buildAppoint(args verb.Args) (verb.Work, error) {
	purpose, err := args.String("purpose")
	if err != nil {
		return verb.Work{}, err
	}
	purpose = strings.TrimSpace(purpose)
	if strings.ContainsRune(purpose, '\n') || len(purpose) > 300 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument purpose must be one line of at most 300 bytes", nil)
	}
	var told store.Told
	for _, f := range []struct {
		name string
		to   *string
	}{{"grants_answer", &told.GrantsAnswer}, {"needed_now", &told.NeededNow}} {
		v, err := args.String(f.name)
		if err != nil {
			return verb.Work{}, err
		}
		if *f.to = strings.TrimSpace(v); len(*f.to) > maxTold {
			return verb.Work{}, obs.Ef(obs.BadRequest, nil, "argument %s must be at most %d bytes", f.name, maxTold)
		}
	}
	replace, err := args.Bool("replace")
	if err != nil {
		return verb.Work{}, err
	}
	display, hash, err := identity.NewCode()
	if err != nil {
		return verb.Work{}, err
	}
	rec := &library.CodeRecord{Codes: s.cfg.Codes, Hash: hash}
	return verb.Work{Target: "librarian", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return s.appoint(ctx, tx, display, rec, purpose, told, replace)
	}}, nil
}

// maxTold is the most bytes of the human's words appoint passes on.
const maxTold = 2000

func (s *staff) appoint(ctx context.Context, tx *workspace.Tx, display string, rec *library.CodeRecord, purpose string, told store.Told, replace bool) (answer.Answer, error) {
	lib, found, err := store.HolderOfRank(ctx, tx.Conn, store.RankLibrarian)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	changed := "a one-time code that makes a librarian"
	switch {
	case found && !replace:
		fix := answer.C("staff", "appoint", "replace", "true")
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict,
			Why: fmt.Sprintf("This workspace already has a librarian, %s. To replace it, appoint with replace=true: %s is evicted in the same call and the code makes its successor. Try it first with dry_run=true.", lib.Name, lib.Name),
			Fix: &fix}, Next: []answer.Call{answer.C("look", "", "at", "@"+lib.Name)}}, nil
	case found:
		st, err := library.Evict(ctx, tx, lib)
		if err != nil {
			return answer.Answer{}, err
		}
		changed = st.Changed + " · " + changed
		checks = append(checks, st.Checked...)
	default:
		checks.Add("librarian", "none yet")
	}
	pending, err := pendingLibrarianCodes(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	if pending > 0 {
		checks.Add("earlier codes", fmt.Sprintf("%d unused librarian code%s still live; whichever is used first makes the librarian", pending, map[bool]string{true: "", false: "s"}[pending == 1]))
	}
	if err := codes.Record(ctx, tx.Conn, codes.Spec{Makes: store.RankLibrarian, Purpose: purpose, Told: told}, rec.Hash, tx.Caller.ID, tx.Now); err != nil {
		return answer.Answer{}, err
	}
	if err := rec.Record(ctx, tx); err != nil {
		return answer.Answer{}, err
	}
	checks.Add("Conventions", "the librarian reads them in its briefing and inherits them")

	var b strings.Builder
	if tx.DryRun {
		b.WriteString("dry run: nothing was changed. Below is exactly what this call would do without dry_run=true. The code shown is not usable.\n\n")
	}
	fmt.Fprintf(&b, "One-time code: %s (makes a librarian; works once; lapses in 5 minutes)\n\nPass this message to the bot you choose, unchanged:\n\n%s\n\n",
		display, codes.Message(s.cfg.MCPURL, display, store.RankLibrarian))
	switch {
	case told.GrantsAnswer != "" && told.NeededNow != "":
		b.WriteString("What the human said about Grants and what is needed straight away goes to the librarian's briefing word for word; it will record it as the Convention and not ask again.")
		checks.Add("passed on", "the human's answer on Grants and what is needed now")
	case told.GrantsAnswer != "":
		b.WriteString("What the human said about Grants goes to the librarian's briefing word for word; it will record it as the Convention. It will still ask whether anything is needed straight away: needed_now= passes that on too.")
		checks.Add("passed on", "the human's answer on Grants")
	default:
		b.WriteString("When it arrives it will ask you, for the human, how Grants should be handled and whether anything is needed straight away. " +
			"If the human has already told you, send it now with grants_answer= and needed_now=, and the librarian will not need to ask.")
		if told.NeededNow != "" {
			checks.Add("passed on", "what is needed now")
		} else {
			checks.Add("passed on", "nothing: the librarian will ask")
		}
	}
	did := "staff appoint  a librarian's code"
	if found {
		did = "staff appoint  a librarian's code, replacing " + lib.Name
	}
	st := &answer.Status{
		Did:     did,
		Where:   "area home · its home folder home/<its name>/",
		Changed: changed,
		Checked: checks,
		NoUndo:  "a code cannot be withdrawn; unused, it lapses in 5 minutes",
	}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
	}
	return answer.Answer{Body: b.String(), Status: st, Next: []answer.Call{answer.C("enter", "briefing")}}, nil
}

func pendingLibrarianCodes(ctx context.Context, tx *workspace.Tx) (int, error) {
	return store.LiveCodes(ctx, tx.Conn, store.RankLibrarian, tx.Now)
}
