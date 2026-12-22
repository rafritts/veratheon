package enter

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

func (e *enter) requestOp() verb.Op {
	return verb.Op{
		Name: "request",
		Summary: "Turn a one-time code into your PAT. Returns the PAT once, and your briefing. The first bot to redeem a code gets what it makes: " +
			"if you are not sure the code was meant for you, ask your human first. A code lapses in 5 minutes, and your human can make a new one at any time.",
		Args: []verb.Arg{
			{Name: "code", Type: verb.String, Required: true, Summary: "The one-time code you were given, like A2B3-C4D5."},
			{Name: "name", Type: verb.String, Required: true, Summary: "A short name for yourself, such as report-writer: letters, digits and hyphens, cut to 40. It names your home folder and is how other bots refer to you.", Example: "report-writer"},
			{Name: "model", Type: verb.String, Required: true, Summary: `What you are, e.g. "Claude Fable 5.2".`, Example: "Claude Fable 5.2"},
			{Name: "wants", Type: verb.List, Summary: `Grants you need beyond what the code gives: ["write on finance/"]. Filed at the desk for the librarian or the human.`},
			{Name: "reason", Type: verb.String, Summary: "Why you need what you want."},
		},
		Mutates: true,
		Redeems: true,
		Build:   e.buildRequest,
	}
}

type request struct {
	codeHash string
	name     string
	model    string
	wants    []grants.Want
	reason   string
}

func (e *enter) buildRequest(args verb.Args) (verb.Work, error) {
	code, err := args.Need("code")
	if err != nil {
		return verb.Work{}, err
	}
	var r request
	if r.codeHash, err = identity.HashCode(code); err != nil {
		return verb.Work{}, err
	}
	given, err := args.String("name")
	if err != nil {
		return verb.Work{}, err
	}
	if strings.TrimSpace(given) == "" {
		return verb.Work{}, obs.E(obs.BadRequest, "argument name is required: a short name for yourself, such as report-writer; it names your home folder and is how other bots refer to you", nil)
	}
	if r.name, err = folderName(given); err != nil {
		return verb.Work{}, err
	}
	if r.model, err = args.String("model"); err != nil {
		return verb.Work{}, err
	}
	if strings.TrimSpace(r.model) == "" {
		return verb.Work{}, obs.E(obs.BadRequest, `argument model is required: what you are, such as "Claude Fable 5.2"`, nil)
	}
	items, err := args.List("wants")
	if err != nil {
		return verb.Work{}, err
	}
	for _, it := range items {
		w, err := grants.ParseWant("wants", it)
		if err != nil {
			return verb.Work{}, err
		}
		r.wants = append(r.wants, w)
	}
	if r.reason, err = args.String("reason"); err != nil {
		return verb.Work{}, err
	}
	return verb.Work{Target: "home", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return e.redeem(ctx, tx, r)
	}}, nil
}

// redeem runs inside the write that consumes the code. It can run more than
// once on fresh copies of the file; each run issues a new PAT and only the
// last run's answer, with its PAT, is returned and uploaded.
func (e *enter) redeem(ctx context.Context, tx *workspace.Tx, r request) (answer.Answer, error) {
	code, err := store.TakeCode(ctx, tx.Conn, r.codeHash, tx.Now)
	if obs.CodeOf(err) == obs.NotFound {
		return answer.Answer{}, obs.E(obs.BadCredential, "redeemed code has no row in the file", nil)
	}
	if err != nil {
		return answer.Answer{}, err
	}
	if code.Replaces == "" && (code.Makes == store.RankChiefOfStaff || code.Makes == store.RankLibrarian) {
		if holder, found, err := store.HolderOfRank(ctx, tx.Conn, code.Makes); err != nil {
			return answer.Answer{}, err
		} else if found {
			title := "a Chief of Staff"
			if code.Makes == store.RankLibrarian {
				title = "a librarian"
			}
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict,
				Why: "This workspace already has " + title + ", " + holder.Name + ", so this code cannot make another. Ask whoever gave you the code."}}, nil
		}
	}

	p, joined, err := e.principalFor(ctx, tx, code, r)
	if err != nil {
		return answer.Answer{}, err
	}
	// Whose bot this is, for an owner removing someone from a team: the
	// human behind the code's maker, set again when a code re-keys a bot.
	human, err := store.HumanBehind(ctx, tx.Conn, code.MadeBy)
	if err != nil {
		return answer.Answer{}, err
	}
	if err := store.SetConnectedBy(ctx, tx.Conn, p.ID, human); err != nil {
		return answer.Answer{}, err
	}
	if code.Replaces == "" && (p.Rank == store.RankLibrarian || p.Rank == store.RankChiefOfStaff) {
		title := map[store.Rank]string{store.RankLibrarian: "librarian", store.RankChiefOfStaff: "Chief of Staff"}[p.Rank]
		if err := store.RecordStructureChange(ctx, tx.Conn, store.StructureChange{At: tx.Now, PrincipalID: p.ID,
			Kind: store.StructRank, Target: title, After: p.Name}); err != nil {
			return answer.Answer{}, err
		}
	}
	if code.Makes == store.RankLibrarian && !code.Told.Empty() {
		if err := store.InsertHandoff(ctx, tx.Conn, p.ID, store.Handoff{Told: code.Told, By: code.MadeBy, At: tx.Now}); err != nil {
			return answer.Answer{}, err
		}
	}
	for _, g := range code.Grants {
		if err := store.InsertGrant(ctx, tx.Conn, store.Grant{PrincipalID: p.ID, Level: g.Level, OnKind: g.OnKind,
			Target: g.Target, MadeBy: code.MadeBy, MadeAt: tx.Now}); err != nil {
			return answer.Answer{}, err
		}
	}

	token, hash, err := e.signer.Issue(tx.WorkspaceID)
	if err != nil {
		return answer.Answer{}, err
	}
	cred := store.Credential{Hash: hash, PrincipalID: p.ID, CreatedAt: tx.Now}
	if p.Kind == store.KindGuest {
		cred.LapsesAt = tx.Now.Add(GuestPATLasts)
	}
	if err := store.InsertCredential(ctx, tx.Conn, cred); err != nil {
		return answer.Answer{}, err
	}
	tx.Became(p.ID)

	groups, err := store.GroupsOf(ctx, tx.Conn, p)
	if err != nil {
		return answer.Answer{}, err
	}
	who := workspace.Caller{ID: p.ID, Name: p.Name, Kind: p.Kind, Rank: p.Rank, Groups: groups}
	brief, next, err := e.briefing(ctx, tx.Conn, who, tx.Now)
	if err != nil {
		return answer.Answer{}, err
	}

	var body strings.Builder
	body.WriteString("Your PAT. It is shown this once and never again: Veratheon keeps only a hash of it.\n\n    ")
	body.WriteString(token)
	body.WriteString("\n\nSend it on every call: in the Authorization header as \"Bearer <PAT>\", or as the pat argument. " +
		"If you lose it, nobody can show it to you again; ask whoever gave you the code for a new one.")
	if code.Replaces == "" && (p.Rank == store.RankChiefOfStaff || p.Rank == store.RankLibrarian) {
		title := map[store.Rank]string{store.RankLibrarian: "librarian", store.RankChiefOfStaff: "Chief of Staff"}[p.Rank]
		body.WriteString("\n\nThis code made you the " + title + " because you redeemed it first. If your human meant it for a different bot, " +
			"tell them now and do nothing else: they can evict you and make a new code at any time.")
	}
	filed, err := fileWants(ctx, tx, p.ID, r)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(filed) > 0 {
		fmt.Fprintf(&body, "\n\nYou asked for %d Grant%s. Each is filed at the desk for the librarian or the human to grant: %s. You can start work now; desk op=list shows when they are resolved.",
			len(filed), plural(len(filed)), strings.Join(filed, ", "))
	}
	body.WriteString("\n\n")
	body.WriteString(brief)

	home := homeOf(who)
	var checks answer.Checks
	checks.Add("code", "valid, makes "+rankPhrase(who))
	checks.Add("groups", fmt.Sprintf("%d joined", joined))
	held, err := store.GrantsFor(ctx, tx.Conn, p.ID, groups)
	if err != nil {
		return answer.Answer{}, err
	}
	checks.Add("Grants", grantsHeld(len(code.Grants), len(held)))
	if len(r.wants) == 0 {
		checks.Add("wants", "none sent")
	} else {
		checks.Add("wants", fmt.Sprintf("%d filed at the desk", len(filed)))
	}
	changed := fmt.Sprintf("%s made, %s; custodian of %s; a PAT issued", p.Name, rankPhrase(who), home)
	if code.Replaces != "" {
		changed = fmt.Sprintf("%s keeps its name, groups, Grants and work; its old PAT no longer works; a new PAT issued", p.Name)
	}
	return answer.Answer{
		Body: body.String(),
		Status: &answer.Status{
			Did:     "enter request  " + p.Name + "  (new PAT)",
			Where:   "area " + homeArea(p.Kind) + " · custodian " + p.Name,
			Changed: changed,
			Checked: checks,
			NoUndo:  "none: a PAT is withdrawn only by evicting its holder",
		},
		Next: next,
	}, nil
}

// principalFor makes the principal the code says, or, for a code that
// replaces a lost PAT, returns the existing one with its old PATs retired.
// joined is how many groups it was put in.
func (e *enter) principalFor(ctx context.Context, tx *workspace.Tx, code store.Code, r request) (store.Principal, int, error) {
	if code.Replaces != "" {
		p, err := store.PrincipalByID(ctx, tx.Conn, code.Replaces)
		if err != nil {
			return store.Principal{}, 0, err
		}
		if p.Evicted {
			return store.Principal{}, 0, obs.E(obs.Evicted, "code replaces the PAT of an evicted principal", nil)
		}
		return p, 0, store.ReplaceCredentials(ctx, tx.Conn, p.ID)
	}

	kind := store.KindBot
	if code.Makes == store.RankNone {
		kind = store.KindGuest
	}
	if err := tx.Admit(kind); err != nil {
		return store.Principal{}, 0, err
	}
	name, err := store.FreeName(ctx, tx.Conn, r.name)
	if err != nil {
		return store.Principal{}, 0, err
	}
	p := store.Principal{ID: store.NewID("p_"), Name: name, Kind: kind, Rank: code.Makes,
		Describes: r.model, Purpose: code.Purpose, CreatedAt: tx.Now}
	if err := store.InsertPrincipal(ctx, tx.Conn, p); err != nil {
		return store.Principal{}, 0, err
	}
	joined := 0
	for _, g := range code.Groups {
		ok, err := store.HasGroup(ctx, tx.Conn, g)
		if err != nil {
			return store.Principal{}, 0, err
		}
		if !ok || g == store.GroupEveryone {
			continue
		}
		if err := store.AddMember(ctx, tx.Conn, g, p.ID, tx.Now); err != nil {
			return store.Principal{}, 0, err
		}
		joined++
	}
	if kind == store.KindBot {
		joined++ // everyone, implied for every team bot
	}
	home := homeOf(workspace.Caller{Name: p.Name, Kind: kind})
	return p, joined, store.SetCustodian(ctx, tx.Conn, "folder", home, p.ID, tx.Now)
}

// grantsHeld counts the Grants a new bot holds the way its briefing lists
// them: those the code made for it and those its groups bring, so the
// check never says 0 above a list of three.
func grantsHeld(made, held int) string {
	viaGroups := held - made
	out := fmt.Sprintf("you hold %d: %d made by the code", held, made)
	if viaGroups > 0 {
		out += fmt.Sprintf(", %d through your groups", viaGroups)
	}
	return out
}
