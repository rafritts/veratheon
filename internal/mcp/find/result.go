package find

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Passages: how wide a line of a hit is, in full and as lines.
const (
	passageWidth = 110
	lineWidth    = 96
	extraWidth   = 120
)

// fullUpTo is the most hits an answer shows full when show= is not sent:
// a few hits are read closely, many are scanned.
const fullUpTo = 3

// littleText is when a doc's extracted text is too short for its size to
// be searched with confidence: a scan, or a file whose words did not come
// out. At least this big, with text under size/littleTextRatio.
const (
	littleTextSize  = 64 * 1024
	littleTextRatio = 2000
)

// result is a search done: every hit, the page shown, and what the
// answer says around it.
type result struct {
	s        *searcher
	matches  []match
	related  []string
	hits     []hit
	closed   hidden
	tooBig   []string
	shown    []shown
	from, to int // the page, from 1, inclusive; to < from when empty
	counts   map[string]int
	rowsHeld int64
	blind    []store.SearchEntry // docs with little or no text, when nothing was found
	looser   *looser
	near     []nearWord // index words near those that matched nothing
	show     string     // how much of each hit: showPaths, showLines or showFull
	// hiddenWho is who answers for the area holding the most hidden
	// matches, and the groups holding a Grant there.
	hiddenWho string
	lineup    []int       // indexes into hits, alike ones folded: what pages are cut from
	alike     map[int]int // how many hits fold into a hit, by its index
	// outside is the words no hit holds that something outside the filters
	// does, by position; unsearched names what a word in nothing may still
	// be in.
	outside    map[int]bool
	unsearched string
	// guests is how many guests the caller may see, counted when the
	// search asks for bots or names guests (see guests.go).
	guests int
}

// shown is one hit on the page, with what it says beyond its entry.
type shown struct {
	hit
	passages []search.Passage
	extra    string    // the source, old path, columns or address that matched, when the text did not
	threads  int       // open comment threads on it
	little   bool      // a doc with little text for its size
	on       string    // what a comment's thread is on
	alike    int       // hits titled alike folded into this one
	purpose  string    // a bot's or group's purpose, when no line of it matched
	brief    bool      // shown as paths: past the first page of a search shown whole
	said     *saidLine // a comment in its open threads holding the words
}

// page picks the hits shown: limit of them from from, or every one when
// there are no more than SearchShownAll and the bot set no limit, those
// past the first SearchShown as paths alone.
func (res *result) page() {
	r := res.s.r
	res.fold()
	n := len(res.lineup)
	limit := r.limit
	whole := !r.limitAsked && r.from == 1 && n <= limits.SearchShownAll
	if whole {
		limit = n
	}
	res.from = r.from
	res.to = min(n, r.from+limit-1)
	res.show = r.show
	if res.show == "" {
		res.show = showLines
		if n <= fullUpTo {
			res.show = showFull
		}
	}
	for i := res.from - 1; i < res.to; i++ {
		at := res.lineup[i]
		res.shown = append(res.shown, shown{hit: res.hits[at], alike: res.alike[at], brief: whole && i >= limits.SearchShown})
	}
}

// terms is every term the answer marks in passages: the words too common
// to narrow are left out when others are there, so the line shown is the
// one holding the rare words.
func (res *result) terms() []search.Term {
	var out []search.Term
	rare := !allCommon(res.matches)
	for _, m := range res.matches {
		if !m.partial && !(rare && m.common) {
			out = append(out, m.term)
		}
	}
	return append(out, res.s.r.any...)
}

// prepare reads what the page shows beyond the index: the matching lines
// of each hit's text, open threads, and, around it, what was searched.
func (res *result) prepare(ctx context.Context) error {
	s, conn := res.s, res.s.tx.Conn
	terms := res.terms()
	for i := range res.shown {
		h := &res.shown[i]
		if h.rows != nil {
			if err := s.fillRows(ctx, h.rows); err != nil {
				return err
			}
			if res.show != showPaths && !h.brief {
				if err := s.threadSaid(ctx, h, terms); err != nil {
					return err
				}
			}
			continue
		}
		if res.show != showPaths && !h.brief {
			text, err := store.SearchText(ctx, conn, h.e)
			if err != nil {
				return err
			}
			max, width := 1, lineWidth
			if res.show == showFull {
				max, width = min(len(terms), 3), passageWidth
			}
			h.passages = search.Passages(text, terms, max, width)
			switch {
			case len(h.passages) == 0 && (h.e.Kind == kindBot || h.e.Kind == kindGroup):
				// A roster (kind=guest, no words) says what each is for.
				first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
				h.purpose = clipped(first, lineWidth)
			case len(h.passages) == 0 && h.e.Extra != "" && anyCovered(h.e.Extra, terms):
				h.extra = clipped(h.e.Extra, extraWidth)
			}
		}
		var err error
		switch h.e.Kind {
		case kindNote, kindDoc:
			if s.visitor() {
				break // threads are the team's own talk
			}
			if h.threads, err = store.OpenThreadsOn(ctx, conn, h.e.Kind, h.e.Name); err != nil {
				return err
			}
			if res.show != showPaths && !h.brief {
				if err := s.threadSaid(ctx, h, terms); err != nil {
					return err
				}
			}
		case kindComment:
			if t, ok := s.thread(ctx, h.e.Scope); ok {
				h.on = comment.FromThread(t, s.people).Label
			}
		}
		h.little = littleDoc(h.e)
	}
	res.counts = s.counts
	res.rowsHeld = s.rowsHeld
	if s.r.guestsPointed() {
		var err error
		if res.guests, err = s.countGuests(ctx); err != nil {
			return err
		}
	}
	if err := res.hiddenAbout(ctx); err != nil {
		return err
	}
	if err := res.explainWords(ctx); err != nil {
		return err
	}
	if len(res.hits) == 0 {
		return res.explainNothing(ctx)
	}
	return nil
}

// littleDoc says whether a doc's text is missing or too short for its
// size to trust a search of it.
func littleDoc(e store.SearchEntry) bool {
	if e.Kind != kindDoc {
		return false
	}
	return e.TextLen < 0 || (e.Size >= littleTextSize && e.TextLen < e.Size/littleTextRatio)
}

func anyCovered(text string, terms []search.Term) bool {
	for _, ok := range search.Covered(text, terms) {
		if ok {
			return true
		}
	}
	return false
}

func clipped(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if c := search.Clip(s, n); c != s {
		return c + "…"
	}
	return s
}
