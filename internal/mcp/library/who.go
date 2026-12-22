package library

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// who is a Grant's or a membership's subject: a group or one principal.
type who struct {
	group *store.Group
	bot   *store.Principal
}

// String is "group sales" or "bot ops-bot" ("guest coder" for a guest).
func (w who) String() string {
	if w.group != nil {
		return "group " + w.group.Name
	}
	if w.bot.Kind == store.KindGuest {
		return "guest " + w.bot.Name
	}
	return "bot " + w.bot.Name
}

// Ref is how a call names it: "@sales".
func (w who) Ref() string {
	if w.group != nil {
		return "@" + w.group.Name
	}
	return "@" + w.bot.Name
}

func (w who) grant(level, onKind, target string) store.Grant {
	g := store.Grant{Level: level, OnKind: onKind, Target: target}
	if w.group != nil {
		g.Group = w.group.Name
	} else {
		g.PrincipalID = w.bot.ID
	}
	return g
}

// whoArg reads a who= argument: "@sales", "sales".
func whoArg(s string) (string, error) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "@"))
	if s == "" || strings.ContainsAny(s, " \t\n/#@") {
		return "", obs.E(obs.BadRequest, "argument who must name a bot or a group, such as @sales or @ops-bot", nil)
	}
	return s, nil
}

// findWho finds a group, else an active bot or guest, by name. A name that
// is neither is a refusal offering the nearest names.
func findWho(ctx context.Context, tx *workspace.Tx, name string, groups bool) (who, *answer.Refusal, error) {
	if groups {
		g, err := store.GroupByName(ctx, tx.Conn, name)
		if err == nil {
			return who{group: &g}, nil, nil
		}
		if obs.CodeOf(err) != obs.NotFound {
			return who{}, nil, err
		}
	}
	p, err := store.PrincipalByName(ctx, tx.Conn, name)
	switch {
	case err == nil && p.Kind.Agent() && !p.Evicted:
		return who{bot: &p}, nil, nil
	case err != nil && obs.CodeOf(err) != obs.NotFound:
		return who{}, nil, err
	}
	near, err := nearNames(ctx, tx, name, groups)
	if err != nil {
		return who{}, nil, err
	}
	what := "bot"
	if groups {
		what = "bot or group"
	}
	r := &answer.Refusal{Code: obs.NotFound, Why: "There is no " + what + " named @" + name + " in this workspace.", Closest: near}
	if len(near) > 0 {
		fix := answer.C("look", "", "at", near[0])
		r.Fix = &fix
	}
	return who{}, r, nil
}

func nearNames(ctx context.Context, tx *workspace.Tx, name string, groups bool) ([]string, error) {
	var cands []string
	ps, err := store.Principals(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		if p.Kind.Agent() && !p.Evicted {
			cands = append(cands, "@"+p.Name)
		}
	}
	if groups {
		gs, err := store.Groups(ctx, tx.Conn)
		if err != nil {
			return nil, err
		}
		for _, g := range gs {
			cands = append(cands, "@"+g.Name)
		}
	}
	return refs.Nearest("@"+name, cands, 3), nil
}

// members is who a Grant to w reaches: the bot, or the group's active
// members (every active team bot for everyone).
func members(ctx context.Context, tx *workspace.Tx, w who) ([]store.Principal, error) {
	if w.bot != nil {
		return []store.Principal{*w.bot}, nil
	}
	ps, err := store.Principals(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	if w.group.Name == store.GroupEveryone {
		var out []store.Principal
		for _, p := range ps {
			if p.Kind == store.KindBot && !p.Evicted {
				out = append(out, p)
			}
		}
		return out, nil
	}
	ids, err := store.GroupMembers(ctx, tx.Conn, w.group.Name)
	if err != nil {
		return nil, err
	}
	in := map[string]bool{}
	for _, id := range ids {
		in[id] = true
	}
	var out []store.Principal
	for _, p := range ps {
		if in[p.ID] && !p.Evicted {
			out = append(out, p)
		}
	}
	return out, nil
}
