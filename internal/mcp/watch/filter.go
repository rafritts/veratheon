package watch

import (
	"context"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/roster"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/refs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// filterSpec is the trail filter as sent, checked but not yet resolved
// against the file.
type filterSpec struct {
	who, verb, op, target, outcome string
	since, until                   string
}

// outcomes are the outcome= values: the trail's outcomes, and human (the
// human's own calls).
var outcomes = map[string]bool{"ok": true, "refused": true, "invalid": true, "retry": true, "failed": true, "human": true}

func readFilter(args verb.Args) (filterSpec, error) {
	var f filterSpec
	var err error
	if f.who, err = callerName(args, "who"); err != nil {
		return f, err
	}
	v, err := args.String("verb")
	if err != nil {
		return f, err
	}
	if f.verb, f.op, err = splitVerb(v); err != nil {
		return f, err
	}
	if f.target, err = args.String("target"); err != nil {
		return f, err
	}
	f.target = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(f.target), "table "))
	if f.outcome, err = args.String("outcome"); err != nil {
		return f, err
	}
	f.outcome = strings.ToLower(strings.TrimSpace(f.outcome))
	if f.outcome != "" && !outcomes[f.outcome] {
		return f, obs.E(obs.BadRequest, "argument outcome must be ok, refused, invalid, retry, failed or human", nil)
	}
	if f.since, err = args.String("since"); err != nil {
		return f, err
	}
	if f.until, err = args.String("until"); err != nil {
		return f, err
	}
	return f, nil
}

// splitVerb reads "note", "note write" or "note op=write".
func splitVerb(s string) (string, string, error) {
	fields := strings.Fields(strings.ToLower(s))
	switch len(fields) {
	case 0:
		return "", "", nil
	case 1:
		return fields[0], "", nil
	case 2:
		return fields[0], strings.TrimPrefix(fields[1], "op="), nil
	}
	return "", "", obs.E(obs.BadRequest, `argument verb must be a verb, or a verb and an op such as "note write"`, nil)
}

// filter is a filterSpec resolved against the file.
type filter struct {
	spec   filterSpec
	who    *store.Principal
	from   time.Time
	to     time.Time // zero: now
	last   bool      // from is the caller's last digest
	noLast bool      // since=last was asked and there was no earlier digest
}

// resolve finds the caller and settles the window. defSince is the window
// used when since= was not sent ("" for all time).
func (s filterSpec) resolve(ctx context.Context, tx *workspace.Tx, people *roster.People, defSince string) (filter, *answer.Refusal, error) {
	f := filter{spec: s}
	if s.who != "" {
		p, ref := findCaller(people, s.who)
		if ref != nil {
			return f, ref, nil
		}
		f.who = &p
	}
	since := s.since
	if strings.TrimSpace(since) == "" {
		since = defSince
	}
	var err error
	switch strings.ToLower(strings.TrimSpace(since)) {
	case "":
	case sinceLast:
		at, ok, err := lastDigest(ctx, tx)
		if err != nil {
			return f, nil, err
		}
		if ok {
			f.from, f.last = at, true
		} else {
			f.from, f.noLast = tx.Now.Add(-24*time.Hour), true
		}
	default:
		if f.from, err = parseWhen("since", since, tx.Now); err != nil {
			return f, nil, err
		}
	}
	if s.until != "" {
		if f.to, err = parseWhen("until", s.until, tx.Now); err != nil {
			return f, nil, err
		}
	}
	return f, nil, nil
}

// findCaller finds a principal by name, or refuses with the nearest names.
func findCaller(people *roster.People, name string) (store.Principal, *answer.Refusal) {
	if p, ok := people.ByName(name); ok {
		return p, nil
	}
	var cands []string
	for _, p := range people.All() {
		cands = append(cands, "@"+p.Name)
	}
	near := refs.Nearest("@"+name, cands, 3)
	fix := answer.C("watch", "overview")
	return store.Principal{}, &answer.Refusal{
		Code:    obs.NotFound,
		Why:     "There is no caller named @" + name + " in this workspace.",
		Closest: near,
		Fix:     &fix,
	}
}

// nameOf names a v_log principal id: a name, or what an empty id means.
func nameOf(people *roster.People, id string) string {
	if id == "" {
		return "(unauthenticated)"
	}
	return people.Name(id)
}

// cond is the WHERE clause the filter makes over v_log.
func (f filter) cond() cond {
	var c cond
	if f.who != nil {
		c.add("principal_id = ?", f.who.ID)
	}
	if f.spec.verb != "" {
		c.add("verb = ?", f.spec.verb)
	}
	if f.spec.op != "" {
		c.add("op = ?", f.spec.op)
	}
	if t := f.spec.target; t != "" {
		if strings.HasSuffix(t, "/") {
			c.prefix("target", t)
		} else {
			c.add("target = ?", t)
		}
	}
	switch f.spec.outcome {
	case "":
	case "human":
		c.add("caller_kind = 'human'")
	default:
		c.add("outcome = ?", f.spec.outcome)
	}
	if !f.from.IsZero() {
		c.add("at >= ?", store.FormatTime(f.from))
	}
	if !f.to.IsZero() {
		c.add("at < ?", store.FormatTime(f.to))
	}
	return c
}

// window says in words what time the filter covers.
func (f filter) window(now time.Time) string {
	var s string
	switch {
	case f.last:
		s = "since your last digest, " + stamp(f.from, now)
	case f.noLast:
		s = "the last 24 hours, since " + stamp(f.from, now) + ": no earlier digest of yours is recorded"
	case f.from.IsZero():
		s = "all recorded time"
	default:
		s = "since " + stamp(f.from, now)
	}
	if !f.to.IsZero() {
		s += ", until " + stamp(f.to, now)
	}
	return s
}

// narrowed says which filters other than time are in force: "who tyrant ·
// verb note write"; "" when none.
func (f filter) narrowed() string {
	var parts []string
	if f.who != nil {
		parts = append(parts, "who "+f.who.Name)
	}
	if f.spec.verb != "" {
		parts = append(parts, strings.TrimSpace("verb "+f.spec.verb+" "+f.spec.op))
	}
	if f.spec.target != "" {
		parts = append(parts, "target "+f.spec.target)
	}
	if f.spec.outcome != "" {
		parts = append(parts, "outcome "+f.spec.outcome)
	}
	return strings.Join(parts, " · ")
}

// pairs are the filter as call arguments, so a next: call keeps it.
func (f filter) pairs() []string {
	var out []string
	if f.who != nil {
		out = append(out, "who", "@"+f.who.Name)
	}
	if f.spec.verb != "" {
		out = append(out, "verb", strings.TrimSpace(f.spec.verb+" "+f.spec.op))
	}
	if f.spec.target != "" {
		out = append(out, "target", f.spec.target)
	}
	if f.spec.outcome != "" {
		out = append(out, "outcome", f.spec.outcome)
	}
	if !f.from.IsZero() {
		out = append(out, "since", f.from.UTC().Format("2006-01-02T15:04"))
	}
	if !f.to.IsZero() {
		out = append(out, "until", f.to.UTC().Format("2006-01-02T15:04"))
	}
	return out
}

// lastDigest is when the caller last asked for a digest. The digest's own
// v_log row is the record: a read row reaches the file with the next write,
// or within a minute, so no extra state and no extra write is needed.
func lastDigest(ctx context.Context, tx *workspace.Tx) (time.Time, bool, error) {
	var at string
	err := tx.Conn.QueryRowContext(ctx,
		`SELECT coalesce(max(at), '') FROM v_log
		 WHERE verb = 'watch' AND op = 'digest' AND outcome = 'ok' AND principal_id = ? AND at < ?`,
		tx.Caller.ID, store.FormatTime(tx.Now)).Scan(&at)
	if err != nil {
		return time.Time{}, false, obs.E(obs.Internal, "find the last digest", err)
	}
	if at == "" {
		return time.Time{}, false, nil
	}
	t, err := store.ParseTime(at)
	return t, err == nil, err
}
