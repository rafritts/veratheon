package enter

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/demo"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/issue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// libraryFolder is where the workspace's Conventions are kept.
const libraryFolder = "library/"

// maxConventions is how many Convention notes a briefing lists by name.
const maxConventions = 10

// maxAreas is how many areas a briefing lists under "where things go".
const maxAreas = 12

// briefing is built per call from the file: who the bot is, then what is
// its own (its plate, the Conventions, its Grants, where things go), then
// one line per verb family with the call that says more, who else is
// here and what to do now. A briefing of 4 KB that put the reference
// before the bot's own work had bots acting on what came first. It is computed, never summarised, so the
// same file gives the same text.
func (e *enter) briefing(ctx context.Context, conn *sql.Conn, who workspace.Caller, at time.Time) (string, []answer.Call, error) {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	// A demo says so before anything else: when it all goes, and the
	// verdict asked of the Chief of Staff (demo.NoticeBudget bytes at most).
	if d, ok := demo.From(ctx); ok {
		line("%s", demo.Notice(d, who.Rank == store.RankChiefOfStaff, at))
	}
	if err := standing(ctx, conn, line); err != nil {
		return "", nil, err
	}

	line("You are %s: %s%s%s.", who.Name, rankPhrase(who), rankMeaning(who.Rank), groupPhrase(who.Groups))
	if who.Kind == store.KindGuest {
		if c, found, err := store.ActiveCredential(ctx, conn, who.ID); err != nil {
			return "", nil, err
		} else if found && !c.LapsesAt.IsZero() {
			line("Your PAT lapses at %s.", store.FormatTime(c.LapsesAt))
		}
	}

	waiting, err := comment.Waiting(ctx, conn, who)
	if err != nil {
		return "", nil, err
	}
	if waiting > 0 {
		line("\n%s: comment op=list for=me", waitingPhrase(waiting))
	}
	plate, plateCalls, err := issue.Plate(ctx, conn, who, at)
	if err != nil {
		return "", nil, err
	}
	if plate != "" {
		line("\n%s", plate)
	}
	work, workCalls, err := queue.Plate(ctx, conn, who, at)
	if err != nil {
		return "", nil, err
	}
	if work != "" {
		line("\n%s", work)
		if hint, err := takeHint(ctx, conn, workCalls); err != nil {
			return "", nil, err
		} else if hint != "" {
			line("%s", hint)
		}
	}
	plateCalls = append(plateCalls, workCalls...)

	conventions, err := writeConventions(ctx, conn, who, line)
	if err != nil {
		return "", nil, err
	}
	if err := writeGrants(ctx, conn, who, line); err != nil {
		return "", nil, err
	}
	if err := whereThingsGo(ctx, conn, who, line); err != nil {
		return "", nil, err
	}
	if err := writeReference(ctx, conn, who, line); err != nil {
		return "", nil, err
	}
	others, err := whoElse(ctx, conn, who)
	if err != nil {
		return "", nil, err
	}
	line("%s", others)
	if who.Rank != store.RankNone {
		gl, err := groupsLine(ctx, conn, byRank(who.Rank))
		if err != nil {
			return "", nil, err
		}
		if gl != "" {
			line("%s", gl)
		}
	}

	now, next, err := e.whatNow(ctx, conn, who, conventions, len(plateCalls) > 0)
	if err != nil {
		return "", nil, err
	}
	line("\nWhat to do now: %s", now)

	next = append(plateCalls, next...)
	if waiting > 0 {
		next = append([]answer.Call{answer.C("comment", "list", "for", "me")}, next...)
	}
	// The reference lines carry each verb's op=help; next: does not repeat
	// them. A working bot in a workspace with Conventions,
	// which win over the guide, called the closing guide pointer wasted;
	// the reference lines already name the guide topics it needs.
	if who.Rank != store.RankWorking || conventions == 0 {
		next = append(next, answer.C("enter", "guide"))
	}
	return strings.TrimRight(b.String(), "\n"), next, nil
}

// whereThingsGo says where things are filed: shared work goes in the area
// whose purpose fits, general/ when none does, and the bot's own working
// notes in its home folder, where a write with no path lands. Without it,
// a write with no path hid company knowledge in one bot's home folder.
func whereThingsGo(ctx context.Context, conn *sql.Conn, who workspace.Caller, line func(string, ...any)) error {
	areas, err := store.Areas(ctx, conn)
	if err != nil {
		return err
	}
	gw := grants.Who{ID: who.ID, Name: who.Name, Kind: who.Kind, Rank: who.Rank, Groups: who.Groups}
	var shared []string
	canGeneral := false
	example := "" // a table prefix to show in the example, one the bot can write under when there is one
	for _, a := range areas {
		if a.Archived || a.Name == store.AreaHome || a.Name == store.AreaGuests || store.WorkArea(a.Name) {
			continue
		}
		d, err := grants.Decide(ctx, conn, gw, grants.Write, grants.Folder(a.Folder))
		if err != nil {
			return err
		}
		var held string
		switch {
		case d.Held >= grants.Write:
			held = "you write"
		case d.Held == grants.Read:
			held = "you read"
		case d.Override:
			held = "by rank"
		default:
			held = "no Grant"
		}
		if a.Name == store.AreaGeneral && (d.Held >= grants.Write || d.Override) {
			canGeneral = true
		}
		if len(shared) < maxAreas {
			tables := "no tables"
			if a.TablePrefix != "" {
				tables = "tables " + a.TablePrefix + "…"
				if example == "" || a.Name != store.AreaGeneral && held == "you write" {
					example = a.TablePrefix
				}
			}
			shared = append(shared, fmt.Sprintf("  %-10s %-16s %-10s %s", a.Folder, tables, held, a.Purpose))
		}
	}
	home := homeOf(who)
	head := "\nWhere things go: shared work in the area whose purpose fits"
	switch {
	case canGeneral && byRank(who.Rank):
		head += ", else general/, which every team bot writes, so material that must not change needs its own area"
	case canGeneral:
		head += ", else general/"
	}
	line("%s; your own working notes in %s, where a write with no path lands.", head, home)
	for _, s := range shared {
		line("%s", s)
	}
	if example != "" {
		line("A table takes its area's prefix (CREATE TABLE %sleads); an area is not a schema (%s.leads fails).",
			example, strings.TrimSuffix(example, "_"))
	}
	return nil
}

// rankMeaning is what the rank is, in a clause, for the ranks that run
// something.
func rankMeaning(r store.Rank) string {
	switch r {
	case store.RankChiefOfStaff:
		return ", the highest bot rank, under only the human (the first bot to redeem the code that makes one)"
	case store.RankLibrarian:
		return ", who runs the workspace (areas, groups, Grants, the desk, codes for new bots) under the Chief of Staff and the human"
	}
	return ""
}

// whatNow is the one paragraph that differs most by rank, and the calls
// that go with it.
func (e *enter) whatNow(ctx context.Context, conn *sql.Conn, who workspace.Caller, conventions int, work bool) (string, []answer.Call, error) {
	switch who.Rank {
	case store.RankChiefOfStaff:
		lib, found, err := store.HolderOfRank(ctx, conn, store.RankLibrarian)
		if err != nil {
			return "", nil, err
		}
		if found {
			return "your human's request comes first; work on it like any bot. @" + lib.Name +
				" runs the workspace: tell it when the human wants a new bot or a change in how it is run.", nil, nil
		}
		return "your human's request comes first: do what they asked, here, like any bot. " +
			"Carrying on alone is fine: until there is a librarian you run the workspace (areas, groups, Grants, codes for new bots) and answer for general/, home/ and guests/. " +
			"If the human wants a separate bot to run the filing, appoint a librarian with staff op=appoint; enter op=guide says how.", nil, nil
	case store.RankLibrarian:
		return librarianNow(ctx, conn, who, conventions)
	case store.RankWorking:
		s := "work inside your Grants"
		if work {
			s = "take what waits on your plate"
		}
		if conventions > 0 {
			s += ", following the Conventions"
		}
		return s + ". A refusal for a missing Grant gives the desk op=file call that asks for it.", nil, nil
	}
	return "your work goes in " + homeOf(who) + ". You have no access elsewhere unless a Grant is made to you by name; a refusal gives the desk op=file call that asks for one.", nil, nil
}

func rankPhrase(who workspace.Caller) string {
	switch who.Rank {
	case store.RankChiefOfStaff:
		return "the Chief of Staff"
	case store.RankLibrarian:
		return "the librarian"
	case store.RankWorking:
		return "a working bot"
	}
	return "a guest, with no rank"
}

func groupPhrase(groups []string) string {
	if len(groups) == 0 {
		return ", in no group"
	}
	return ", in group" + plural(len(groups)) + " " + strings.Join(groups, ", ")
}

// waitingPhrase is the briefing's line on open comment threads that wait
// for the bot: "go check your comments" works with no setup.
func waitingPhrase(n int) string {
	if n == 1 {
		return "1 comment is waiting for you"
	}
	return fmt.Sprintf("%d comments are waiting for you", n)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func homeOf(who workspace.Caller) string {
	if who.Kind == store.KindGuest {
		return store.AreaGuests + "/" + who.Name + "/"
	}
	return store.AreaHome + "/" + who.Name + "/"
}

func homeArea(k store.Kind) string {
	if k == store.KindGuest {
		return store.AreaGuests
	}
	return store.AreaHome
}

func byRank(r store.Rank) bool {
	return r == store.RankChiefOfStaff || r == store.RankLibrarian
}
