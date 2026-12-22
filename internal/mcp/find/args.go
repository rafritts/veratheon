package find

import (
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Kinds a search can return. A Convention is a note under library/; it
// is asked for by kind=convention or area=library.
const (
	kindNote    = "note"
	kindDoc     = "doc"
	kindTable   = "table"
	kindRow     = "row"
	kindPointer = "pointer"
	kindBot     = "bot"
	// kindGuest is a bot from outside the workspace: indexed as a bot,
	// asked for apart (kind=guest), and left out of kind=bot.
	kindGuest      = "guest"
	kindGroup      = "group"
	kindComment    = "comment"
	kindDesk       = "desk"
	kindConvention = "convention"
	kindIssue      = "issue"
	kindItem       = "item" // a queue item
)

// teamOnly says whether a kind is the team's own work and talk, which a
// visitor of a public workspace never sees.
func teamOnly(k string) bool {
	switch k {
	case kindGroup, kindComment, kindDesk, kindIssue, kindItem:
		return true
	}
	return false
}

var allKinds = []string{kindNote, kindConvention, kindDoc, kindTable, kindRow, kindPointer, kindBot, kindGuest, kindGroup, kindComment, kindDesk, kindIssue, kindItem}

// kindWords are the other ways a bot writes a kind.
var kindWords = map[string]string{
	"request": kindDesk, "desk_request": kindDesk, "thread": kindComment, "ticket": kindIssue, "queue": kindItem, "queue_item": kindItem,
	"file": kindDoc, "document": kindDoc, "record": kindRow, "library": kindConvention,
}

// Sorts.
const (
	sortBest     = "best"
	sortRecent   = "recent"
	sortPath     = "path"
	sortPathBack = "-path"
	sortVersions = "versions"
)

// How much of each hit the answer shows (show=): its ref and title alone,
// a line and its best matching passage, or everything with up to three
// passages. Unasked, a few hits are shown full and more as lines.
const (
	showPaths = "paths"
	showLines = "lines"
	showFull  = "full"
)

// request is one search as the bot asked for it.
type request struct {
	q        string
	query    search.Query
	kinds    map[string]bool // empty: every kind
	area     string
	under    []string // folders, each ending in /: a hit lies under one
	notUnder []string // folders no hit lies under
	current  bool     // leave out stale material: archived, under an archive folder, replaced
	versions versions
	show     string // "" lets the answer choose
	table    string
	author   string // a name, as sent
	since    time.Time
	before   time.Time
	in       []string // title, path, body, rows; empty: all
	any      []search.Term
	not      []search.Term
	// changed is "" (either), "yes" (changed since it was made: version
	// above 1) or "no".
	changed     string
	sort        string
	limit       int
	limitAsked  bool
	from        int // the first hit shown, from 1
	sinceText   string
	beforeText  string
	kindsAsSent string
	pairs       []string // the call as sent, for the calls the answer offers
}

func readRequest(args verb.Args, now time.Time) (request, error) {
	r := request{sort: sortBest, limit: limits.SearchShown, from: 1}
	var err error
	if r.q, err = queryArg(args); err != nil {
		return r, err
	}
	if len(r.q) > limits.SearchQueryBytes {
		return r, obs.Ef(obs.BadRequest, nil, "argument q is over %d bytes: send the words that matter", limits.SearchQueryBytes)
	}
	r.query = search.Parse(r.q, limits.SearchWords)
	if r.kindsAsSent, err = args.String("kind"); err != nil {
		return r, err
	}
	if r.kinds, err = readKinds(r.kindsAsSent); err != nil {
		return r, err
	}
	if r.area, err = args.String("area"); err != nil {
		return r, err
	}
	r.area = strings.ToLower(strings.Trim(strings.TrimSpace(r.area), "/"))
	if r.under, r.notUnder, err = readFolders(args); err != nil {
		return r, err
	}
	if r.area == "library" {
		// The library is not an area: it is the folder of Conventions.
		r.area, r.under = "", []string{note.ConventionsFolder}
	}
	if r.current, err = args.Bool("current"); err != nil {
		return r, err
	}
	if r.versions, err = readVersions(args); err != nil {
		return r, err
	}
	if r.show, err = readShow(args); err != nil {
		return r, err
	}
	if r.table, err = args.String("table"); err != nil {
		return r, err
	}
	r.table = strings.TrimPrefix(strings.TrimSpace(r.table), "#")
	if r.author, err = args.String("author"); err != nil {
		return r, err
	}
	r.author = strings.TrimPrefix(strings.TrimSpace(r.author), "@")
	if r.sinceText, err = args.String("since"); err != nil {
		return r, err
	}
	if r.since, err = readWhen("since", r.sinceText, now); err != nil {
		return r, err
	}
	if r.beforeText, err = args.String("before"); err != nil {
		return r, err
	}
	if r.before, err = readWhen("before", r.beforeText, now); err != nil {
		return r, err
	}
	if r.in, err = readIn(args); err != nil {
		return r, err
	}
	if r.any, err = readTerms(args, "any"); err != nil {
		return r, err
	}
	if r.not, err = readTerms(args, "not"); err != nil {
		return r, err
	}
	if r.changed, err = readChanged(args); err != nil {
		return r, err
	}
	if r.sort, err = args.String("sort"); err != nil {
		return r, err
	}
	switch r.sort = strings.ToLower(strings.TrimSpace(r.sort)); r.sort {
	case "":
		r.sort = sortBest
	case sortBest, sortRecent, sortPath, sortPathBack, sortVersions:
	case "newest", "latest", "new":
		r.sort = sortRecent
	case "name", "alpha":
		r.sort = sortPath
	case "path-desc", "path_desc", "-name":
		r.sort = sortPathBack
	default:
		return r, obs.E(obs.BadRequest, "argument sort must be best, recent, path, -path or versions", nil)
	}
	_, r.limitAsked = args["limit"]
	if r.limit, err = args.Int("limit", limits.SearchShown); err != nil {
		return r, err
	}
	if r.limit < 1 || r.limit > limits.SearchShownMax {
		return r, obs.Ef(obs.BadRequest, nil, "argument limit must be from 1 to %d", limits.SearchShownMax)
	}
	if r.from, err = args.Int("from", 1); err != nil {
		return r, err
	}
	if r.from < 1 {
		return r, obs.E(obs.BadRequest, "argument from is the first hit to show, counting from 1", nil)
	}
	if len(r.query.Terms) == 0 && len(r.any) == 0 && !r.filtered() {
		return r, obs.E(obs.BadRequest, "argument q must hold at least one word of letters or digits, unless kind, area, under, table, author, since, before, changed or versions says what to list", nil)
	}
	return r, nil
}

// filtered says whether anything other than q narrows the search.
func (r request) filtered() bool {
	return len(r.kinds) > 0 || r.area != "" || len(r.under) > 0 || len(r.notUnder) > 0 || r.table != "" || r.author != "" ||
		!r.since.IsZero() || !r.before.IsZero() || r.changed != "" || r.current || r.versions.op != ""
}

// wants says whether the search includes kind k.
func (r request) wants(k string) bool {
	if len(r.kinds) == 0 {
		return true
	}
	if k == kindNote && r.kinds[kindConvention] {
		return true
	}
	if k == kindBot && r.kinds[kindGuest] {
		return true
	}
	return r.kinds[k]
}

// inRows says whether in= allows rows; inItems whether it allows items.
func (r request) inRows() bool  { return len(r.in) == 0 || contains(r.in, "rows") }
func (r request) inItems() bool { return len(r.in) == 0 || len(r.in) > 1 || r.in[0] != "rows" }

// columns is the index columns in= names, nil for all.
func (r request) columns() []string {
	var out []string
	for _, v := range r.in {
		switch v {
		case "title":
			out = append(out, store.ColTitle)
		case "path":
			out = append(out, store.ColName, store.ColExtra)
		case "body":
			out = append(out, store.ColBody)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
