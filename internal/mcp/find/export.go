package find

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// The same search, as data, for the website's search box: the HTTP API's
// GET /v1/workspaces/{id}/search. It takes find's arguments and reads with
// the same rules, so a human and a visitor are shown what the same call
// shows them through MCP: a visitor sees no comments, desk requests or
// groups.

// Result is one search, shaped for JSON.
type Result struct {
	Query   string   `json:"q"`
	Words   []Word   `json:"words"`
	Ignored []string `json:"ignored"`
	// Operators is OR, AND or NOT written in capitals, which find does not
	// read: any=, every word, and not= do what they mean.
	Operators []string `json:"operators_not_read"`
	Dropped   []string `json:"words_left_out"` // past the most words a query reads
	Related   []string `json:"also_searched"`
	Total     int      `json:"total"`
	// Listed is the hits the pages are cut from: Total less Folded, the
	// hits titled alike folded into one. From and To count in Listed.
	Listed int `json:"listed"`
	Folded int `json:"folded"`
	// HoldsAll is the hits holding every word of the query: 0 when a word
	// matched nothing. HoldsOthers is the hits holding every word that
	// matched something; the two are equal when every word did.
	HoldsAll    int            `json:"holds_all_words"`
	HoldsOthers int            `json:"holds_other_words"`
	Show        string         `json:"show"` // paths, lines or full: how much of each hit was read
	From        int            `json:"from"` // from 1
	To          int            `json:"to"`   // inclusive; below From when the page is empty
	Hits        []Hit          `json:"hits"`
	Kinds       map[string]int `json:"by_kind"`
	Areas       map[string]int `json:"by_area"`
	Hidden      map[string]int `json:"hidden_by_area"`       // matches the caller may not read, counted
	HiddenBy    map[string]int `json:"hidden_by_word"`       // the same, by word of the query
	HiddenTo    string         `json:"hidden_ask,omitempty"` // who answers for the area hiding the most
	Searched    map[string]int `json:"searched"`
	Rows        int64          `json:"rows_searched"`
	TooBig      []string       `json:"tables_not_indexed"`
	// Unsearched names what a word in nothing may still be in: "not
	// searchable: 3 docs with little or no text".
	Unsearched string `json:"unsearched,omitempty"`
	// RowsSkipped says why rows were not searched: filters that apply to
	// items only.
	RowsSkipped string `json:"rows_not_searched,omitempty"`
	// LeftOut is the comments and desk requests a listing by author left
	// out; kind=comment or kind=desk lists them.
	LeftOut int `json:"left_out,omitempty"`
	// Guests is how many guests the caller may see, when the search asked
	// for bots and not guests, or its words name guests: kind=guest lists
	// them, apart from bots.
	Guests int `json:"guests_apart,omitempty"`
	// When nothing was found: the index's words nearest those that matched
	// nothing, the hits the search finds without its filters, and the docs
	// the caller may read with too little text to search.
	Near       []Near   `json:"near_spellings"`
	Looser     *Looser  `json:"looser,omitempty"`
	LittleText []string `json:"little_text_docs"`
}

// Near is a word that matched nothing and the workspace's words nearest it.
type Near struct {
	Word  string   `json:"word"`
	Words []string `json:"near"`
}

// Looser is the same search without its filters.
type Looser struct {
	Hits    int      `json:"hits"`
	Without []string `json:"without"` // the arguments dropped
}

// Word is one term of the query and how it was read.
type Word struct {
	Text string `json:"text"`
	Hits int    `json:"hits"` // hits holding it: an item, or a table whose rows do
	// ReadAs is the index's word when Text was misspelt, or "a91f3e2*" when
	// an identifier's start that matched nothing whole was read as the
	// start of a word.
	ReadAs  string   `json:"read_as,omitempty"`
	Partial bool     `json:"inside_names,omitempty"`
	Forms   []string `json:"forms,omitempty"`      // the index words matched as forms of Text
	Items   int      `json:"items"`                // items in the whole index holding it, readable or not
	Rows    int64    `json:"rows"`                 // rows holding it, a floor when RowsMore
	More    bool     `json:"rows_more,omitempty"`  // Rows is a floor: counting stopped there
	Common  bool     `json:"too_common,omitempty"` // held so widely it orders hits but does not narrow them
	// Outside is a word no hit holds that something outside the filters
	// does; a word with no hits and no Outside is in nothing the caller
	// may read.
	Outside bool `json:"outside_filters,omitempty"`
}

// Person is who changed a hit last: the same object the other routes use,
// with you set for the caller.
type Person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Rank string `json:"rank"`
	You  bool   `json:"you,omitempty"`
}

// Hit is one thing found.
type Hit struct {
	Kind      string     `json:"kind"`
	Ref       string     `json:"ref"` // what look at= takes: a path, #table, @bot, pr-1042, c41
	Title     string     `json:"title"`
	Area      string     `json:"area"`
	Author    *Person    `json:"author,omitempty"`
	ChangedAt *time.Time `json:"changed_at,omitempty"`
	Version   int        `json:"version,omitempty"`
	Archived  bool       `json:"in_archived_area"`
	Stale     string     `json:"stale,omitempty"`        // why it ranks below current material: "replaced by #x · in archive/"
	Score     float64    `json:"score"`                  // how well it answers; higher is better
	Alike     int        `json:"titled_alike,omitempty"` // further hits with this title, folded into this one
	Covered   int        `json:"words_matched"`
	Passages  []Passage  `json:"passages"`
	Rows      *RowHits   `json:"rows,omitempty"`
	Threads   int        `json:"open_threads,omitempty"`
	On        string     `json:"on,omitempty"`      // a comment's: what its thread is on, as #path, #table/key, @bot
	Purpose   string     `json:"purpose,omitempty"` // a bot's or group's, when no line of it matched
	Said      *Said      `json:"said,omitempty"`    // a comment in its open threads holding the words
}

// Said is a comment shown under a hit: its thread and its matching line.
type Said struct {
	Thread  string  `json:"thread"` // c41, what comment op=read id= takes
	Passage Passage `json:"passage"`
}

// Passage is a line of a hit's text that matched, with the matched words'
// byte offsets in Text.
type Passage struct {
	Line  int      `json:"line"`
	Text  string   `json:"text"`
	Marks [][2]int `json:"marks"`
}

// RowHits is the rows of one table that matched.
type RowHits struct {
	Table   string              `json:"table"`
	Matched int64               `json:"matched"`
	More    bool                `json:"more"` // Matched is a floor: counting stopped there
	Columns []string            `json:"columns"`
	Rows    []map[string]string `json:"rows"`
	Keys    []string            `json:"keys"`
}

// Search runs find for the API. A refusal is the same one a bot would get.
func Search(ctx context.Context, tx *workspace.Tx, args verb.Args) (*Result, *answer.Refusal, error) {
	r, err := readRequest(args, tx.Now)
	if err != nil {
		return nil, answer.Refuse(err), nil
	}
	r.pairs = callPairs(args)
	res, ref, err := run(ctx, tx, r)
	if err != nil || ref != nil {
		return nil, ref, err
	}
	return res.export(), nil, nil
}

func (res *result) export() *Result {
	s := res.s
	out := &Result{Query: s.r.q, Words: []Word{}, Ignored: s.r.query.Ignored, Operators: s.r.query.Operators, Dropped: s.r.query.Dropped, Related: res.related,
		Total: len(res.hits), Listed: len(res.lineup), Folded: len(res.hits) - len(res.lineup),
		From: res.from, To: res.to, Hits: []Hit{}, Kinds: map[string]int{}, Areas: map[string]int{},
		Hidden: res.closed.areas, HiddenBy: map[string]int{}, HiddenTo: res.hiddenWho, Searched: map[string]int{},
		Rows: res.rowsHeld, TooBig: res.tooBig, HoldsAll: res.holdingAll(), HoldsOthers: res.holdingOthers(), Show: res.show,
		Unsearched: res.unsearched, LeftOut: s.leftOut, Guests: res.guests, Near: []Near{}, LittleText: []string{}}
	if !s.rowsAsked() && s.r.inRows() && s.r.wants(kindRow) && len(res.matches) > 0 {
		out.RowsSkipped = "under, author, since, before, changed and versions apply to items only"
	}
	for i, m := range res.matches {
		w := Word{Text: m.term.Text, ReadAs: m.fixed, Partial: m.partial, Items: m.df, Rows: m.rowsDF, More: m.rowsMore,
			Common: m.common, Outside: res.outside[i], Hits: res.holding(i)}
		if len(m.term.Forms) > 1 {
			w.Forms = m.term.Forms[1:]
		}
		for _, k := range res.closed.words[i] {
			out.HiddenBy[m.term.Text] += k
		}
		switch {
		case m.fixed != "":
			w.Text, w.ReadAs = m.fixed, m.term.Words[0]
		case m.term.Begun:
			w.ReadAs = m.term.Words[0] + "*"
		}
		out.Words = append(out.Words, w)
	}
	for _, h := range res.hits {
		out.Kinds[h.kind]++
		if h.area != "" {
			out.Areas[h.area]++
		}
	}
	for _, k := range searchedKinds {
		if n := res.counts[k]; n > 0 && !(s.visitor() && teamOnly(k)) {
			out.Searched[k] = n
		}
	}
	for _, n := range res.near {
		out.Near = append(out.Near, Near{Word: n.word, Words: n.near})
	}
	if res.looser != nil {
		out.Looser = &Looser{Hits: res.looser.n, Without: []string{}}
		if f := res.filterNames(); f != "" {
			out.Looser.Without = strings.Split(f, ", ")
		}
	}
	for _, d := range res.blind {
		out.LittleText = append(out.LittleText, d.Name)
	}
	for _, h := range res.shown {
		out.Hits = append(out.Hits, res.exportHit(h))
	}
	return out
}

func (res *result) exportHit(h shown) Hit {
	x := Hit{Kind: h.kind, Ref: label(h.hit), Title: h.e.Title, Area: h.area, Version: h.e.Version,
		Archived: h.stale.area != "", Stale: h.stale.mark(), Score: math.Round(h.rank*100) / 100, Alike: h.alike,
		Covered: h.covered, Passages: []Passage{}, Threads: h.threads, On: h.on, Purpose: h.purpose}
	if h.said != nil {
		p := h.said.line
		x.Said = &Said{Thread: h.said.thread, Passage: Passage{Line: p.Line, Text: p.Text, Marks: p.Marks}}
	}
	if g := h.rows; g != nil {
		x.Kind, x.Title = kindRow, g.table
		rh := &RowHits{Table: g.table, Matched: g.n, More: g.more, Columns: g.columns, Rows: []map[string]string{}, Keys: []string{}}
		for _, row := range g.rows {
			cells := map[string]string{}
			for _, c := range row.cells {
				cells[c.col] = c.val
			}
			rh.Rows = append(rh.Rows, cells)
			rh.Keys = append(rh.Keys, row.key)
		}
		x.Rows = rh
		return x
	}
	if h.e.Who != "" && h.e.Kind != kindBot {
		x.Author = res.person(h.e.Who)
	}
	if !h.e.At.IsZero() {
		at := h.e.At
		x.ChangedAt = &at
	}
	for _, p := range h.passages {
		x.Passages = append(x.Passages, Passage{Line: p.Line, Text: p.Text, Marks: p.Marks})
	}
	return x
}

// person is a principal as the other routes show one; a principal no
// longer recorded keeps its id and is named so.
func (res *result) person(id string) *Person {
	s := res.s
	p := &Person{ID: id, Name: s.people.Name(id), You: id == s.tx.Caller.ID}
	for _, x := range s.people.All() {
		if x.ID == id {
			p.Kind, p.Rank = string(x.Kind), string(x.Rank)
		}
	}
	return p
}
