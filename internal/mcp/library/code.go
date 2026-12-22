package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/codes"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

func (l *lib) codeOp() verb.Op {
	return verb.Op{
		Name:    "code",
		Summary: "Make a one-time code for a new working bot or guest, with the message to paste to it. like=<bot> copies a bot's groups; for=<bot> gives a bot that lost its PAT a new one.",
		Args: []verb.Arg{
			{Name: "kind", Type: verb.String, Summary: "bot (default) or guest."},
			{Name: "groups", Type: verb.List, Summary: `Groups it joins: ["sales"].`},
			{Name: "grants", Type: verb.List, Summary: `Grants to it by name: ["write on finance/"].`},
			{Name: "purpose", Type: verb.String, Summary: "What it is for: one line, at most 300 bytes."},
			{Name: "like", Type: verb.String, Summary: "Copy this bot's groups: @sales-bot."},
			{Name: "for", Type: verb.String, Summary: "A bot that lost its PAT; sent alone."},
		},
		Mutates:       true,
		NotForSupport: true,
		Rank:          rank,
		Build:         l.buildCode,
	}
}

type codeArgs struct {
	spec       codes.Spec
	like, for_ string
}

func (l *lib) buildCode(args verb.Args) (verb.Work, error) {
	c, err := readCodeArgs(args)
	if err != nil {
		return verb.Work{}, err
	}
	display, hash, err := identity.NewCode()
	if err != nil {
		return verb.Work{}, err
	}
	m := &codeMaker{cfg: l.cfg, display: display, rec: CodeRecord{Codes: l.cfg.Codes, Hash: hash}}
	return verb.Work{Target: "code", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return m.make(ctx, tx, c)
	}}, nil
}

func readCodeArgs(args verb.Args) (codeArgs, error) {
	var c codeArgs
	kind, err := args.String("kind")
	if err != nil {
		return c, err
	}
	switch strings.TrimSpace(kind) {
	case "", "bot":
		c.spec.Makes = store.RankWorking
	case "guest":
		c.spec.Makes = store.RankNone
	default:
		return c, obs.E(obs.BadRequest, "argument kind must be bot or guest; a librarian is appointed with staff op=appoint", nil)
	}
	gs, err := args.List("groups")
	if err != nil {
		return c, err
	}
	for _, g := range gs {
		s, ok := g.(string)
		if !ok {
			return c, obs.E(obs.BadRequest, "argument groups must be a list of group names", nil)
		}
		name, err := cleanName("groups", s)
		if err != nil {
			return c, err
		}
		if name != store.GroupEveryone {
			c.spec.Groups = append(c.spec.Groups, name)
		}
	}
	items, err := args.List("grants")
	if err != nil {
		return c, err
	}
	for _, it := range items {
		w, err := grants.ParseWant("grants", it)
		if err != nil {
			return c, err
		}
		c.spec.Grants = append(c.spec.Grants, store.CodeGrant{Level: w.Level.String(), OnKind: w.On.Kind, Target: w.On.Name})
	}
	p, err := args.String("purpose")
	if err != nil {
		return c, err
	}
	if c.spec.Purpose, err = oneLine("purpose", p); err != nil {
		return c, err
	}
	for _, f := range []struct {
		name string
		dst  *string
	}{{"like", &c.like}, {"for", &c.for_}} {
		s, err := args.String(f.name)
		if err != nil {
			return c, err
		}
		if strings.TrimSpace(s) != "" {
			if *f.dst, err = whoArg(s); err != nil {
				return c, obs.Ef(obs.BadRequest, nil, "argument %s must name a bot, such as @sales-bot", f.name)
			}
		}
	}
	if c.for_ != "" && (c.like != "" || len(gs) > 0 || len(items) > 0 || c.spec.Purpose != "" || kind != "") {
		return c, obs.E(obs.BadRequest, "argument for is sent alone: the bot keeps its own groups, Grants and purpose", nil)
	}
	return c, nil
}

// codeMaker carries the code from Build through Run. Run may run more than
// once on fresh copies of the file; the code is the same each time.
type codeMaker struct {
	cfg     Config
	display string
	rec     CodeRecord
}

func (m *codeMaker) make(ctx context.Context, tx *workspace.Tx, c codeArgs) (answer.Answer, error) {
	spec := c.spec
	var checks answer.Checks
	makes := "a working bot"
	if spec.Makes == store.RankNone {
		makes = "a guest"
	}
	if c.for_ != "" {
		w, ref, err := findWho(ctx, tx, c.for_, false)
		if err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, err
		}
		if w.bot.Rank == store.RankChiefOfStaff || (w.bot.Rank == store.RankLibrarian && tx.Caller.Rank != store.RankChiefOfStaff) {
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.RankRequired,
				Why: "A new PAT for " + w.bot.Name + " is made by a rank above it: the human, or the Chief of Staff for the librarian."}}, nil
		}
		spec = codes.Spec{Makes: w.bot.Rank, Replaces: w.bot.ID}
		makes = "a new PAT for " + w.bot.Name
		checks.Add(w.bot.Name, "keeps its name, groups, Grants and work; its old PAT stops when the code is used")
	}
	if c.like != "" {
		w, ref, err := findWho(ctx, tx, c.like, false)
		if err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, err
		}
		groups, err := store.GroupsOf(ctx, tx.Conn, *w.bot)
		if err != nil {
			return answer.Answer{}, err
		}
		seen := map[string]bool{}
		for _, g := range spec.Groups {
			seen[g] = true
		}
		copied := 0
		for _, g := range groups {
			if g != store.GroupEveryone && !seen[g] {
				spec.Groups = append(spec.Groups, g)
				copied++
			}
		}
		checks.Add("like "+w.bot.Name, fmt.Sprintf("%d group%s copied; its Grants by name are not", copied, plural(copied)))
	}
	for i, g := range spec.Grants {
		on, err := grants.Resolve(ctx, tx.Conn, grants.On{Kind: g.OnKind, Name: g.Target})
		if obs.CodeOf(err) == obs.NotFound {
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Why: "A Grant in grants= names an area or table that does not exist: " + g.Target + "."}}, nil
		}
		if err != nil {
			return answer.Answer{}, err
		}
		spec.Grants[i] = store.CodeGrant{Level: g.Level, OnKind: on.Kind, Target: on.Name}
	}
	err := codes.Record(ctx, tx.Conn, spec, m.rec.Hash, tx.Caller.ID, tx.Now)
	if obs.CodeOf(err) == obs.NotFound {
		fix := answer.C("library", "view")
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Why: "A group in groups= does not exist. Make it first with library op=group, or leave it out.", Fix: &fix}}, nil
	}
	if err != nil {
		return answer.Answer{}, err
	}
	if err := m.rec.Record(ctx, tx); err != nil {
		return answer.Answer{}, err
	}

	if c.for_ == "" {
		checks.Add("groups", fmt.Sprintf("%d, all exist%s", len(spec.Groups), everyoneNote(spec.Makes)))
		checks.Add("Grants by name", fmt.Sprintf("%d, none on library/", len(spec.Grants)))
	}
	if spec.Purpose == "" && c.for_ == "" {
		checks.Add("purpose", "none given: its briefing will not say what it is for")
	}
	var b strings.Builder
	if tx.DryRun {
		b.WriteString("This is the code this call would make. It is not usable: nothing was recorded.\n\n")
	}
	fmt.Fprintf(&b, "One-time code: %s (makes %s; works once; lapses in 5 minutes)\n\nPass this message to the agent unchanged:\n\n%s",
		m.display, makes, codes.Message(m.cfg.MCPURL, m.display, spec.Makes))
	st := &answer.Status{
		Did:     "library code  makes " + makes,
		Where:   whereNew(spec),
		Changed: describeSpec(spec),
		Checked: checks,
		NoUndo:  "a code cannot be withdrawn; unused, it lapses in 5 minutes. Once used, evict with library op=evict who=@<its name>",
	}
	a := finish(tx, st, "", answer.C("desk", "list"), answer.C("library", "view"))
	a.Body = strings.TrimSpace(a.Body + "\n\n" + b.String())
	return a, nil
}

func everyoneNote(r store.Rank) string {
	if r == store.RankNone {
		return "; a guest is not in everyone"
	}
	return "; also everyone, as every team bot is"
}

func whereNew(s codes.Spec) string {
	if s.Makes == store.RankNone {
		return "area guests · its home folder guests/<its name>/"
	}
	return "area home · its home folder home/<its name>/"
}

func describeSpec(s codes.Spec) string {
	if s.Replaces != "" {
		return "a code that replaces a lost PAT"
	}
	parts := []string{"a code for " + map[bool]string{true: "a guest", false: "a working bot"}[s.Makes == store.RankNone]}
	if len(s.Groups) > 0 {
		parts = append(parts, "groups "+strings.Join(s.Groups, ", "))
	}
	if len(s.Grants) > 0 {
		var gs []string
		for _, g := range s.Grants {
			gs = append(gs, g.Level+" on "+grants.On{Kind: g.OnKind, Name: g.Target}.String())
		}
		parts = append(parts, "Grants "+strings.Join(gs, ", "))
	}
	if s.Purpose != "" {
		parts = append(parts, fmt.Sprintf("purpose %q", s.Purpose))
	}
	return strings.Join(parts, " · ")
}
