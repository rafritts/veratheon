package doc

import (
	"bytes"
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/extract"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

func addOp(d *deps) verb.Op {
	return verb.Op{
		Name:    "add",
		Summary: "File a doc in one call, its bytes base64 in the call (up to 512 KB). Without a path it lands in your home folder. Its text is extracted.",
		Mutates: true,
		Args: []verb.Arg{
			{Name: "path", Type: verb.String, Summary: "Such as finance/q3.pdf: letters, digits, - _ . and /, at most 512 bytes. Left out: your home folder."},
			bytesArg, typeArg, descriptionArg, sourcesArg, declareArg,
		},
		Build: func(args verb.Args) (verb.Work, error) { return buildAdd(d, args) },
	}
}

type addArgs struct {
	path, typ, description, declare string
	sources                         []string
	in                              inline
}

func buildAdd(d *deps, args verb.Args) (verb.Work, error) {
	var a addArgs
	var err error
	if a.path, err = optPath(args); err != nil {
		return verb.Work{}, err
	}
	if a.in, err = needBytes(args); err != nil {
		return verb.Work{}, err
	}
	if a.typ, err = optType(args); err != nil {
		return verb.Work{}, err
	}
	if a.typ == "" {
		a.typ = typeFor(a.path, a.in.data[:min(512, len(a.in.data))])
	}
	if a.description, _, err = optDescription(args); err != nil {
		return verb.Work{}, err
	}
	if a.sources, err = optSources(args); err != nil {
		return verb.Work{}, err
	}
	if a.declare, err = optDeclare(args); err != nil {
		return verb.Work{}, err
	}
	target := a.path
	if target == "" {
		target = "(home folder)"
	}
	f := &filing{d: d, in: a.in, typ: a.typ}
	return verb.Work{Target: target, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runAdd(ctx, tx, f, a)
	}, After: f.after}, nil
}

func runAdd(ctx context.Context, tx *workspace.Tx, f *filing, a addArgs) (answer.Answer, error) {
	f.reset(tx)
	s, err := newSession(ctx, tx, a.declare, retry{})
	if err != nil {
		return answer.Answer{}, err
	}
	lead := ""
	if a.path == "" {
		var refusal *answer.Answer
		if a.path, refusal, err = s.homePath(ctx, a.description, a.typ); err != nil || refusal != nil {
			return derefAnswer(refusal), err
		}
		lead = "No path was given, so the doc is filed in your home folder as " + a.path + "."
	}
	s.again = a.retry()
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Write, grants.Item(a.path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	if taken, err := s.pathTaken(ctx, a.path, 0); err != nil || taken != nil {
		return derefAnswer(taken), err
	}
	text, err := f.text(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	next := withText(store.Doc{Path: a.path, Type: a.typ, Size: int64(len(f.in.data)), SHA256: f.in.sha256,
		Description: a.description, Event: store.DocCreate}, text)
	return s.apply(ctx, change{
		op: "add", lead: lead, newBytes: true, sources: a.sources,
		changed: "new doc · " + typeWords(a.typ) + ", " + answer.Size(len(f.in.data)) + " · sha256 " + shortHash(f.in.sha256),
		store:   f.store,
	}, next, 0)
}

func (a addArgs) retry() retry {
	pairs := []string{"path", a.path, "bytes", "…"}
	if a.description != "" {
		pairs = append(pairs, "description", "…")
	}
	if len(a.sources) > 0 {
		pairs = append(pairs, "sources", "…")
	}
	return retry{op: "add", pairs: pairs, argFor: map[string]string{
		rules.FixPath: "path", rules.FixTitle: "description", rules.FixSources: "sources",
	}}
}

// filing is inline bytes on their way in. Run can run more than once on
// fresh copies of the file; the extraction is done once and kept.
type filing struct {
	d     *deps
	in    inline
	typ   string
	ws    string
	ran   bool // the bytes were stored by an accepted run
	cache *store.DocText
}

func (f *filing) reset(tx *workspace.Tx) { f.ws, f.ran = tx.WorkspaceID, false }

func (f *filing) text(ctx context.Context, tx *workspace.Tx) (store.DocText, error) {
	if f.cache != nil {
		return *f.cache, nil
	}
	t, err := textOf(ctx, tx, f.in.sha256, func() extract.Result {
		return extract.Extract(ctx, bytes.NewReader(f.in.data), int64(len(f.in.data)), f.typ)
	})
	if err == nil {
		f.cache = &t
	}
	return t, err
}

func (f *filing) store(ctx context.Context) error {
	if err := f.d.putInline(ctx, f.ws, f.in, f.typ); err != nil {
		return err
	}
	f.ran = true
	return nil
}

// after makes sure the bytes are still there once the row is accepted: the
// orphan sweep may have taken identical bytes that were unreferenced until
// this moment.
func (f *filing) after(ctx context.Context) {
	if !f.ran {
		return
	}
	if err := f.d.putInline(ctx, f.ws, f.in, f.typ); err != nil {
		reportAfter(ctx, "doc: make sure filed bytes are stored", err)
	}
}
