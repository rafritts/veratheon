package note

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// maxBody is the largest note body one call may carry.
const maxBody = limits.NoteBodyBytes

var writeOp = verb.Op{
	Name:    "write",
	Summary: "File a note, replace its text (based_on the version you read) or append to it. Without a path it lands in your home folder.",
	Mutates: true,
	// Bots send text= for the note's text.
	Aliases: map[string]string{"text": "body"},
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Summary: "Where the note lives, such as finance/reports/q3-summary: letters, digits, - _ . and /, at most 512 bytes. Leave it out to file in your home folder under a name made from the title.", Mend: itempath.Mend},
		{Name: "title", Type: verb.String, Summary: "The note's title: one line, at most 300 bytes. Kept as it is when left out of a replace or append."},
		{Name: "body", Type: verb.String, Required: true, Summary: "Markdown: the whole note, or what to add for mode=append. A newline in the JSON string (\\n in JSON) is a newline; a backslash and n that arrive as two characters are kept as written. #path links a note and @name names a bot or group; Veratheon checks both."},
		{Name: "mode", Type: verb.String, Summary: "create (the default for a new path), replace (needs based_on) or append (needs nothing)."},
		{Name: "based_on", Type: verb.Integer, Summary: "For replace: the version you read. If the note moved on, changes to other lines are kept. Not needed over a version you wrote yourself."},
		{Name: "sources", Type: verb.List, Summary: "What this was made from: at most 20 paths, references or plain text."},
		declareArg,
	},
	Build: buildWrite,
}

type writeArgs struct {
	path, title, body, mode string
	basedOn                 int
	declare                 string
	sources                 []string
	titleSent               bool
	own                     bool // based_on was left out over the caller's own version
}

func buildWrite(args verb.Args) (verb.Work, error) {
	var w writeArgs
	var err error
	if w.path, err = args.String("path"); err != nil {
		return verb.Work{}, err
	}
	if itempath.BadChars(strings.TrimSpace(w.path)) {
		return verb.Work{}, obs.E(obs.BadRequest, "argument path may hold only letters, digits, - _ . and /; the note's title, in any words, is set with title=", nil)
	}
	if w.path != "" {
		if w.path, err = itempath.Clean("path", w.path); err != nil {
			return verb.Work{}, err
		}
	}
	if w.title, err = args.String("title"); err != nil {
		return verb.Work{}, err
	}
	w.title, w.titleSent = strings.TrimSpace(w.title), args.Has("title")
	if err := checkTitle("title", w.title); err != nil {
		return verb.Work{}, err
	}
	if !args.Has("body") {
		return verb.Work{}, obs.E(obs.BadRequest, "argument body is required", nil)
	}
	if w.body, err = args.String("body"); err != nil {
		return verb.Work{}, err
	}
	if err := checkBody("body", w.body); err != nil {
		return verb.Work{}, err
	}
	if w.mode, err = args.String("mode"); err != nil {
		return verb.Work{}, err
	}
	if w.basedOn, err = args.Int("based_on", 0); err != nil {
		return verb.Work{}, err
	}
	if w.sources, err = sourcesArg(args); err != nil {
		return verb.Work{}, err
	}
	if w.declare, err = declareFrom(args); err != nil {
		return verb.Work{}, err
	}
	switch w.mode {
	case "":
		w.mode = "create"
		if w.basedOn > 0 {
			w.mode = "replace"
		}
	case "create", "append":
		if args.Has("based_on") {
			return verb.Work{}, obs.Ef(obs.BadRequest, nil, "argument based_on is only for mode=replace")
		}
	case "replace":
		// Left out, it is settled when the note is read: a note whose
		// latest version is the caller's own needs none.
		if w.basedOn < 1 && args.Has("based_on") {
			return verb.Work{}, obs.E(obs.BadRequest, "argument based_on is required for mode=replace: the version you read", nil)
		}
	default:
		return verb.Work{}, obs.E(obs.BadRequest, "argument mode must be create, replace or append", nil)
	}
	if w.path == "" && w.mode != "create" {
		return verb.Work{}, obs.E(obs.BadRequest, "argument path is required for mode=replace and mode=append", nil)
	}
	target := w.path
	if target == "" {
		target = "(home folder)"
	}
	return verb.Work{Target: target, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		a, err := runWrite(ctx, tx, w)
		if err != nil {
			return a, err
		}
		return a, conventionCheck(ctx, tx, &a, w.path)
	}}, nil
}

func sourcesArg(args verb.Args) ([]string, error) {
	if s, ok := args["sources"].(string); ok {
		return cleanSources("sources", []string{s})
	}
	list, err := args.List("sources")
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		s, ok := v.(string)
		if !ok {
			return nil, obs.E(obs.BadRequest, "argument sources must be a list of strings", nil)
		}
		out = append(out, s)
	}
	return cleanSources("sources", out)
}

func runWrite(ctx context.Context, tx *workspace.Tx, w writeArgs) (a answer.Answer, err error) {
	s, err := newSession(ctx, tx, w.declare, retry{})
	if err != nil {
		return answer.Answer{}, err
	}
	defer func() { a, err = s.touched(a, err) }()
	lead := ""
	if w.path == "" {
		var refusal *answer.Answer
		if w.path, refusal, err = homePath(ctx, tx, w); err != nil || refusal != nil {
			if refusal != nil {
				return *refusal, nil
			}
			return answer.Answer{}, err
		}
		lead = "No path was given, so the note is filed in your home folder as " + w.path + "."
	}
	s.again = w.retry()
	s.sent = w.body
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Write, grants.Item(w.path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	cur, exists, err := load(ctx, tx, w.path)
	if err != nil {
		return answer.Answer{}, err
	}
	title := w.title
	if !w.titleSent {
		title = firstHeading(w.body)
	}

	switch {
	case exists && w.mode != "append" && w.basedOn == 0:
		return writeOver(ctx, s, cur, w)
	case !exists && w.mode == "replace":
		return noSuchNote(ctx, tx, s.gate, w.path, func(c string) answer.Call {
			return answer.C("note", "read", "path", c)
		})
	case !exists:
		next := store.Note{Path: w.path, Title: title, Body: w.body, Author: tx.Caller.ID, Why: tx.Why}
		p, err := s.propose(ctx, next, w.sources)
		if err != nil {
			return answer.Answer{}, err
		}
		changed := "new note · " + answer.Lines(len(markdown.Lines(w.body))) + ", " + answer.Size(len(w.body)) + titleChange("", title)
		return s.commit(ctx, change{op: "write", changed: changed, lead: lead}, p, func(n store.Note) (store.Note, error) {
			return store.CreateNote(ctx, tx.Conn, n, tx.Now)
		})
	case w.mode == "append":
		next := cur
		sep := ""
		if cur.Body != "" && !strings.HasSuffix(cur.Body, "\n") {
			sep = "\n"
		}
		next.Body = cur.Body + sep + w.body
		if len(next.Body) > maxBody {
			return answer.Answer{}, obs.Ef(obs.TooLarge, nil, "appending would make the note longer than %s", answer.Size(maxBody))
		}
		if w.titleSent {
			next.Title = w.title
		}
		// Recorded as EventEdit rather than EventWrite because append sends
		// only the tail, never the whole note, so ownLatest will not treat
		// an append as full authorship.
		return s.saveVersion(ctx, "write", store.EventEdit, cur, next, "appended at the end · ", w.sources)
	}
	return replace(ctx, s, cur, w)
}

// retry is the write as sent, for a refusal to print again.
func (w writeArgs) retry() retry {
	pairs := []string{"path", w.path}
	switch w.mode {
	case "replace":
		pairs = append(pairs, "mode", "replace", "based_on", itoa(w.basedOn))
	case "append":
		pairs = append(pairs, "mode", "append")
	}
	if w.titleSent {
		pairs = append(pairs, "title", w.title)
	}
	pairs = append(pairs, "body", "…")
	if len(w.sources) > 0 {
		pairs = append(pairs, "sources", "…")
	}
	return retry{op: "write", pairs: pairs, argFor: map[string]string{
		rules.FixPath: "path", rules.FixTitle: "title", rules.FixBody: "body", rules.FixSources: "sources",
	}}
}

// homePath picks a free name in the caller's home folder.
func homePath(ctx context.Context, tx *workspace.Tx, w writeArgs) (string, *answer.Answer, error) {
	home := tx.Caller.HomeFolder()
	if home == "" {
		return "", &answer.Answer{Refusal: &answer.Refusal{
			Code: obs.BadRequest,
			Why:  "You have no home folder, so a note you file needs a path.",
		}, Next: []answer.Call{answer.LookAt("")}}, nil
	}
	name := slug(w.title)
	if name == "" {
		name = slug(firstHeading(w.body))
	}
	if name == "" {
		name = "note-" + tx.Now.UTC().Format("2006-01-02")
	}
	for i := 1; i <= 1000; i++ {
		p := home + name
		if i > 1 {
			p = fmt.Sprintf("%s%s-%d", home, name, i)
		}
		_, found, err := load(ctx, tx, p)
		if err != nil {
			return "", nil, err
		}
		if !found {
			return p, nil, nil
		}
	}
	return "", nil, obs.E(obs.Conflict, "no free name in the home folder", nil)
}

// alreadyThere refuses a create whose path someone filed first.
func alreadyThere(ctx context.Context, tx *workspace.Tx, people *roster.People, cur store.Note) (answer.Answer, error) {
	first, err := store.NoteVersion(ctx, tx.Conn, cur.ID, 1)
	if err != nil {
		return answer.Answer{}, err
	}
	why := fmt.Sprintf("A note already exists at %s: %s created it %s.", cur.Path, people.Who(tx, first.Author), answer.Ago(tx.Now, first.CreatedAt))
	if cur.Version > 1 {
		why += fmt.Sprintf(" It is at version %d, last changed by %s %s.", cur.Version, people.Who(tx, cur.Author), answer.Ago(tx.Now, cur.UpdatedAt))
	}
	why += " Read it, then replace it with based_on, append to it, or file under another path."
	fix := answer.C("note", "read", "path", cur.Path)
	return answer.Answer{
		Refusal: &answer.Refusal{Code: obs.Conflict, Why: why, Fix: &fix},
		Next:    []answer.Call{answer.C("note", "status", "path", cur.Path), answer.LookAt(itempath.FolderOf(cur.Path))},
	}, nil
}

// saveVersion stores next as a new version over cur, if the Rules that
// apply allow it, and reports it. sources are what this change declares.
func (s *session) saveVersion(ctx context.Context, op, event string, cur, next store.Note, prefix string, sources []string) (answer.Answer, error) {
	next.Author, next.Event, next.Why = s.tx.Caller.ID, event, s.tx.Why
	p, err := s.propose(ctx, next, sources)
	if err != nil {
		return answer.Answer{}, err
	}
	added, removed := lineCounts(cur.Body, next.Body)
	before := cur
	return s.commit(ctx, change{op: op, before: &before, changed: prefix + countsText(added, removed) + titleChange(cur.Title, next.Title)}, p, func(n store.Note) (store.Note, error) {
		return store.UpdateNote(ctx, s.tx.Conn, n, cur.Version, s.tx.Now)
	})
}

// titleChange is the receipt's word on the title, so a bot that sent
// title= sees it set without a second call to check.
func titleChange(before, after string) string {
	switch {
	case after == before:
		return ""
	case after == "":
		return fmt.Sprintf(" · title %q removed", answer.Clip(before, 100))
	case before == "":
		return fmt.Sprintf(" · title %q", answer.Clip(after, 100))
	}
	return fmt.Sprintf(" · title %q → %q", answer.Clip(before, 100), answer.Clip(after, 100))
}
