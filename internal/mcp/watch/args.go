package watch

import (
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// The arguments ops share. One name means one thing on every op, so the
// merged schema in the tool list stays short.
var (
	argBot     = verb.Arg{Name: "bot", Type: verb.String, Summary: "A bot: @runner."}
	argGroup   = verb.Arg{Name: "group", Type: verb.String, Summary: "Bots in this group."}
	argVerb    = verb.Arg{Name: "verb", Type: verb.String, Summary: `"note" or "note write".`}
	argTarget  = verb.Arg{Name: "target", Type: verb.String, Summary: "A path or folder/."}
	argOutcome = verb.Arg{Name: "outcome", Type: verb.String, Summary: "ok, refused (by a Grant, a rank, a Rule or a cap), invalid (refused because the call could not run as sent: bad arguments, rows that would not go in), retry, failed, override (a bot by rank), human (the human's own calls)."}
	argSince   = verb.Arg{Name: "since", Type: verb.String, Summary: "24h, 7d, 2026-11-20, last."}
	argUntil   = verb.Arg{Name: "until", Type: verb.String, Summary: "As since."}
	argAt      = verb.Arg{Name: "at", Type: verb.String, Summary: "A path, folder/ or table x."}
	argPage    = verb.Arg{Name: "page", Type: verb.Integer, Summary: "Page, from 1."}
	argDays    = verb.Arg{Name: "days", Type: verb.Integer, Summary: "Days counted as long."}
)

// filterArgs are the trail filters of log, refusals and stats.
var filterArgs = []verb.Arg{argBot, argGroup, argVerb, argTarget, argOutcome, argSince, argUntil}

// botName reads a bot= argument: "@runner" or "runner"; "" when not sent.
func botName(args verb.Args, name string) (string, error) {
	s, err := args.String(name)
	if err != nil {
		return "", err
	}
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "@"))
	if strings.ContainsAny(s, " \t\n/#@") {
		return "", obs.Ef(obs.BadRequest, nil, "argument %s must name one bot, such as @runner", name)
	}
	return s, nil
}

// days reads days=, between 1 and 3650.
func days(args verb.Args, def int) (int, error) {
	n, err := args.Int("days", def)
	if err != nil {
		return 0, err
	}
	if n < 1 || n > 3650 {
		return 0, obs.E(obs.BadRequest, "argument days must be between 1 and 3650", nil)
	}
	return n, nil
}

// page reads page=, from 1.
func page(args verb.Args) (int, error) {
	n, err := args.Int("page", 1)
	if err != nil {
		return 0, err
	}
	if n < 1 || n > 100000 {
		return 0, obs.E(obs.BadRequest, "argument page must be a whole number from 1", nil)
	}
	return n, nil
}
