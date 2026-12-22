package find

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var searchOp = verb.Op{
	Name:    "search",
	Summary: "Search everything you may read (notes, Conventions, docs, tables and their rows, pointers, bots, groups, comments, your desk requests) by words or a sentence, best first, with the matching lines.",
	Args: []verb.Arg{
		{Name: "q", Type: verb.String, Summary: "Words, a sentence, \"an exact phrase\", a number, or a start* of a word. At most 500 bytes.", Example: "refund annual plans"},
		{Name: "kind", Type: verb.String, Summary: "note, convention, doc, table, row, pointer, bot, guest, group, comment, desk, issue or item (a queue item); several split by commas."},
		{Name: "area", Type: verb.String, Summary: "Only this area; area=library is the Conventions."},
		{Name: "under", Type: verb.List, Summary: "Only notes and docs under one of these folders: runbooks/outage/; -archive/ leaves a folder out."},
		{Name: "current", Type: verb.Boolean, Summary: "true: leave out stale material (archived areas, archive and drafts folders, notes replaced by another)."},
		{Name: "table", Type: verb.String, Summary: "Only this table and its rows."},
		{Name: "author", Type: verb.String, Summary: "Only what this bot changed last (or made): @juno, or me."},
		{Name: "since", Type: verb.String, Summary: "Changed at or after: 2026-03-01, 7d, 12h, 3 weeks, yesterday."},
		{Name: "before", Type: verb.String, Summary: "Changed before: same forms as since."},
		{Name: "in", Type: verb.List, Summary: "Where the words must be: title, path, body, rows."},
		{Name: "any", Type: verb.List, Summary: "At least one of these words or phrases must match too."},
		{Name: "not", Type: verb.List, Summary: "Leave out what holds any of these."},
		{Name: "changed", Type: verb.Boolean, Summary: "true: only what changed since first written (version above 1); false: only what never did."},
		{Name: "versions", Type: verb.String, Summary: "How many versions: >5, >=5, <3 or 4."},
		{Name: "sort", Type: verb.String, Summary: "best (the default), recent, path, -path (path backwards) or versions (most first)."},
		{Name: "limit", Type: verb.Integer, Summary: "Hits per page: 10, at most 50. Up to 25 are shown at once when that is all."},
		{Name: "from", Type: verb.Integer, Summary: "The first hit to show, from 1: the next page's call is offered."},
		{Name: "show", Type: verb.String, Summary: "paths, lines (one matching line per hit) or full (up to three, and who changed it when)."},
	},
	Example: []string{"q", "refund annual plans"},
	Build:   buildSearch,
}

func buildSearch(args verb.Args) (verb.Work, error) {
	// Read once here so a malformed argument is refused at the door with
	// the op's example; again in Run against the workspace's clock.
	if _, err := readRequest(args, time.Now()); err != nil {
		return verb.Work{}, err
	}
	pairs := callPairs(args)
	return verb.Work{Target: "find", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		r, err := readRequest(args, tx.Now)
		if err != nil {
			return answer.Answer{Refusal: answer.Refuse(err)}, nil
		}
		r.pairs = pairs
		res, ref, err := run(ctx, tx, r)
		if err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, err
		}
		tx.Count(obs.Counts{RowsReturned: int64(len(res.shown))})
		return res.answer(), nil
	}}, nil
}

// run is one search: the request read and checked against the workspace,
// the terms matched, the hits gathered, ordered and paged.
func run(ctx context.Context, tx *workspace.Tx, r request) (*result, *answer.Refusal, error) {
	s, err := newSearcher(ctx, tx, r)
	if err != nil {
		return nil, nil, err
	}
	if ref := s.check(); ref != nil {
		return nil, ref, nil
	}
	terms, related, err := s.synonyms(ctx, r.query.Terms)
	if err != nil {
		return nil, nil, err
	}
	if terms, err = s.inflect(ctx, terms); err != nil {
		return nil, nil, err
	}
	ms, err := s.matched(ctx, terms)
	if err != nil {
		return nil, nil, err
	}
	anyTerms, err := s.inflect(ctx, r.any)
	if err != nil {
		return nil, nil, err
	}
	anyM, err := s.matchTerms(ctx, anyTerms)
	if err != nil {
		return nil, nil, err
	}
	if err := s.fill(ctx, anyM); err != nil {
		return nil, nil, err
	}
	notTerms, err := s.inflect(ctx, r.not)
	if err != nil {
		return nil, nil, err
	}
	notExpr := search.Or(exprsOf(notTerms))
	items, closed, err := s.items(ctx, ms, anyM, notExpr)
	if err != nil {
		return nil, nil, err
	}
	var also string
	if len(anyTerms) > 0 {
		also += " AND " + search.Or(exprsOf(anyTerms))
	}
	if notExpr != "" {
		also += " NOT " + notExpr
	}
	rows, closedRows, tooBig, err := s.rows(ctx, ms, also)
	if err != nil {
		return nil, nil, err
	}
	closed.merge(closedRows)
	hits := append(items, rows...)
	s.order(ctx, hits)
	res := &result{s: s, matches: ms, related: related, hits: hits, closed: closed, tooBig: tooBig}
	res.page()
	if err := res.prepare(ctx); err != nil {
		return nil, nil, err
	}
	return res, nil, nil
}

func exprsOf(ts []search.Term) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Expr()
	}
	return out
}

// check refuses an area, table or author that is nothing, offering the
// nearest names, and resolves author= to principal ids.
func (s *searcher) check() *answer.Refusal {
	r := s.r
	if r.area != "" {
		if _, ok := s.areas[r.area]; !ok {
			names := make([]string, 0, len(s.areas))
			for n := range s.areas {
				names = append(names, n)
			}
			return s.notFound("area", "There is no area called "+r.area+". (area=library is the Conventions.)", r.area, names)
		}
	}
	if r.table != "" {
		if _, ok := s.tables[r.table]; !ok {
			names := make([]string, 0, len(s.tables))
			for n := range s.tables {
				if s.tableReadable(n) {
					names = append(names, n)
				}
			}
			return s.notFound("table", "There is no table called "+r.table+".", r.table, names)
		}
	}
	if r.author != "" {
		switch strings.ToLower(r.author) {
		case "me", "you", "myself", "self":
			s.authors = map[string]bool{s.tx.Caller.ID: true}
			return nil
		}
		p, ok := s.people.ByName(r.author)
		if !ok {
			var names []string
			for _, x := range s.people.All() {
				names = append(names, x.Name)
			}
			return s.notFound("author", "No bot or guest here is called "+r.author+".", r.author, names)
		}
		s.authors = map[string]bool{p.ID: true}
	}
	return nil
}

func (s *searcher) notFound(arg, why, sent string, names []string) *answer.Refusal {
	sort.Strings(names)
	closest := refs.Nearest(sent, names, 3)
	ref := &answer.Refusal{Code: obs.NotFound, Why: why, Closest: closest}
	if len(closest) > 0 {
		fix := s.r.call(arg, closest[0])
		ref.Fix = &fix
	} else {
		fix := s.r.call(arg, "")
		ref.Fix = &fix
	}
	return ref
}
