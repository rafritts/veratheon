package doc

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

func reviseOp(d *deps) verb.Op {
	return verb.Op{
		Name: "revise",
		Summary: "Replace a doc's bytes with a new version, based_on the version you read; the old version stays fetchable. " +
			"Bytes inline up to 512 KB; larger: doc op=begin with based_on, then commit.",
		Mutates: true,
		Args:    []verb.Arg{pathArg, bytesArg, reviseBasedOnArg, typeArg, descriptionArg, sourcesArg, declareArg},
		Build:   func(args verb.Args) (verb.Work, error) { return buildRevise(d, args) },
	}
}

// reviseBasedOnArg is based_on for a revise, which a doc whose latest
// version is the caller's own does not need.
var reviseBasedOnArg = verb.Arg{Name: "based_on", Type: verb.Integer, Summary: "The version you read. Not needed over a version you made yourself."}

type reviseArgs struct {
	path, typ, description, declare string
	describe                        bool
	basedOn                         int // 0: left out, settled when the doc is read

	sources []string
}

func buildRevise(d *deps, args verb.Args) (verb.Work, error) {
	var r reviseArgs
	var err error
	if r.path, err = needPath(args); err != nil {
		return verb.Work{}, err
	}
	in, err := needBytes(args)
	if err != nil {
		return verb.Work{}, err
	}
	if args.Has("based_on") {
		if r.basedOn, err = needBasedOn(args); err != nil {
			return verb.Work{}, err
		}
	}
	if r.typ, err = optType(args); err != nil {
		return verb.Work{}, err
	}
	if r.description, r.describe, err = optDescription(args); err != nil {
		return verb.Work{}, err
	}
	if r.sources, err = optSources(args); err != nil {
		return verb.Work{}, err
	}
	if r.declare, err = optDeclare(args); err != nil {
		return verb.Work{}, err
	}
	f := &filing{d: d, in: in, typ: r.typ}
	if f.typ == "" {
		f.typ = typeFor(r.path, in.data[:min(512, len(in.data))])
	}
	return verb.Work{Target: r.path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		f.reset(tx)
		s, err := newSession(ctx, tx, r.declare, r.retry())
		if err != nil {
			return answer.Answer{}, err
		}
		return s.revise(ctx, r, newBytes{size: int64(len(in.data)), sha256: in.sha256, typ: f.typ,
			text: func() (store.DocText, error) { return f.text(ctx, tx) }, store: f.store})
	}, After: f.after}, nil
}

func (r reviseArgs) retry() retry {
	pairs := []string{"path", r.path, "bytes", "…"}
	if r.basedOn > 0 {
		pairs = append(pairs, "based_on", itoa(r.basedOn))
	}
	if len(r.sources) > 0 {
		pairs = append(pairs, "sources", "…")
	}
	return retry{op: "revise", pairs: pairs, argFor: map[string]string{rules.FixTitle: "description", rules.FixSources: "sources"}}
}

// newBytes is a version's bytes, from the call or from an upload, as a
// revise or a filing needs them.
type newBytes struct {
	size   int64
	sha256 string
	typ    string
	text   func() (store.DocText, error)
	store  func(ctx context.Context) error
}

// revise stores new bytes as the next version of the doc at r.path.
func (s *session) revise(ctx context.Context, r reviseArgs, nb newBytes) (answer.Answer, error) {
	tx := s.tx
	if ref, err := grantcheck.Allow(ctx, tx, s.people, grants.Write, grants.Item(r.path)); err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	cur, found, err := load(ctx, tx, r.path)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return noSuchDoc(ctx, s, r.path, func(c string) answer.Call { return answer.C("doc", "status", "path", c) })
	}
	own := false
	if r.basedOn == 0 {
		if own, err = ownLatest(ctx, tx, cur); err != nil {
			return answer.Answer{}, err
		}
		if !own {
			return answer.Answer{}, obs.E(obs.BadRequest, "argument based_on is required: the version you read", nil)
		}
		r.basedOn = cur.Version
	}
	if moved, err := s.movedOn(ctx, cur, r.basedOn, "revised"); err != nil || moved != nil {
		return derefAnswer(moved), err
	}
	next := cur
	next.Type, next.Size, next.SHA256, next.Event = nb.typ, nb.size, nb.sha256, store.DocRevise
	if r.describe {
		next.Description = r.description
	}
	if nb.sha256 == cur.SHA256 && next.Description == cur.Description && next.Type == cur.Type {
		return answer.Answer{
			Body: fmt.Sprintf("These are the same bytes as version %d of %s, and nothing else differs. Nothing was changed.", cur.Version, cur.Path),
			Next: []answer.Call{answer.C("doc", "status", "path", cur.Path), answer.LookAt(itempath.FolderOf(cur.Path))},
		}, nil
	}
	text, err := nb.text()
	if err != nil {
		return answer.Answer{}, err
	}
	next = withText(next, text)
	changed := fmt.Sprintf("new bytes · %s, %s (was %s) · sha256 %s", typeWords(nb.typ), answer.Size(int(nb.size)), answer.Size(int(cur.Size)), shortHash(nb.sha256))
	if nb.sha256 == cur.SHA256 {
		changed = "bytes unchanged"
	}
	if r.describe && next.Description != cur.Description {
		changed += " · description changed"
	}
	if own {
		changed = fmt.Sprintf("replaced version %d, which you made, so no based_on was needed · ", cur.Version) + changed
	}
	return s.apply(ctx, change{op: "revise", changed: changed, newBytes: nb.sha256 != cur.SHA256,
		sources: r.sources, store: nb.store}, next, cur.Version)
}
