package doc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/extract"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

func commitOp(d *deps) verb.Op {
	return verb.Op{
		Name: "commit",
		Summary: "File what was uploaded to the address doc op=begin gave: checks the upload is there at the declared size, " +
			"hashes it and extracts its text. With based_on it revises the doc at path.",
		Mutates: true,
		Args: []verb.Arg{
			{Name: "upload", Type: verb.String, Required: true, Summary: "The id begin gave.", Example: "u0123456789abcdef01234567"},
			{Name: "path", Type: verb.String, Required: true, Summary: "Where the doc lives, as doc op=begin said."},
			{Name: "size", Type: verb.Integer, Required: true, Summary: "The file's size in bytes, as declared to doc op=begin."},
			typeArg, descriptionArg, sourcesArg,
			{Name: "based_on", Type: verb.Integer, Summary: "To revise the doc at path: the version you read."},
			declareArg,
		},
		Build: func(args verb.Args) (verb.Work, error) { return buildCommit(d, args) },
	}
}

type commitArgs struct {
	upload string
	size   int64
	rev    reviseArgs
}

func buildCommit(d *deps, args verb.Args) (verb.Work, error) {
	var c commitArgs
	var err error
	if c.upload, err = args.Need("upload"); err != nil {
		return verb.Work{}, err
	}
	if !blobs.IsUploadID(c.upload) {
		return verb.Work{}, obs.E(obs.BadRequest, "argument upload must be the id doc op=begin gave, such as u0123456789abcdef01234567", nil)
	}
	if c.rev.path, err = needPath(args); err != nil {
		return verb.Work{}, err
	}
	size, err := args.Int("size", 0)
	if err != nil {
		return verb.Work{}, err
	}
	if size < 1 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument size is required: the size declared to doc op=begin", nil)
	}
	c.size = int64(size)
	if c.rev.typ, err = optType(args); err != nil {
		return verb.Work{}, err
	}
	if c.rev.description, c.rev.describe, err = optDescription(args); err != nil {
		return verb.Work{}, err
	}
	if c.rev.sources, err = optSources(args); err != nil {
		return verb.Work{}, err
	}
	if c.rev.basedOn, err = args.Int("based_on", 0); err != nil {
		return verb.Work{}, err
	}
	if c.rev.declare, err = optDeclare(args); err != nil {
		return verb.Work{}, err
	}
	u := &uploaded{d: d, id: c.upload}
	return verb.Work{Target: c.rev.path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runCommit(ctx, tx, u, c)
	}, After: u.after}, nil
}

func (c commitArgs) retry() retry {
	pairs := []string{"upload", c.upload, "path", c.rev.path, "size", fmt.Sprint(c.size)}
	if c.rev.basedOn > 0 {
		pairs = append(pairs, "based_on", itoa(c.rev.basedOn))
	}
	if len(c.rev.sources) > 0 {
		pairs = append(pairs, "sources", "…")
	}
	return retry{op: "commit", pairs: pairs, argFor: map[string]string{rules.FixPath: "path", rules.FixTitle: "description", rules.FixSources: "sources"}}
}

func runCommit(ctx context.Context, tx *workspace.Tx, u *uploaded, c commitArgs) (a answer.Answer, err error) {
	u.ws, u.ran = tx.WorkspaceID, false
	s, err := newSession(ctx, tx, c.rev.declare, c.retry())
	if err != nil {
		return answer.Answer{}, err
	}
	defer func() { a, err = s.touched(a, err) }()
	path := c.rev.path
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Write, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	if c.rev.basedOn == 0 {
		if taken, err := s.pathTaken(ctx, path, 0); err != nil || taken != nil {
			return derefAnswer(taken), err
		}
	}
	obj, err := u.d.blobs.Head(ctx, u.key())
	if obs.CodeOf(err) == obs.NotFound {
		return c.refuse(obs.NotFound, fmt.Sprintf("Nothing has been uploaded for upload %s. Send the bytes with the PUT doc op=begin gave, then commit again; "+
			"if its address has lapsed, begin again. Nothing was filed.", c.upload)), nil
	}
	if err != nil {
		return answer.Answer{}, err
	}
	if obj.Size != c.size {
		return c.refuse(obs.Conflict, fmt.Sprintf("The upload holds %d bytes, but %d were declared. An upload cannot be replaced, so begin again with size=%d "+
			"if that is the whole file, or upload the whole file to a new address. Nothing was filed.", obj.Size, c.size, obj.Size)), nil
	}
	typ := c.rev.typ
	if typ == "" {
		if t, ok := cleanType(obj.Type); ok && t != octetStream {
			typ = t
		} else {
			typ = typeFor(path, nil)
		}
	}
	if err := u.read(ctx, c.size, typ); err != nil {
		return answer.Answer{}, err
	}
	nb := newBytes{size: c.size, sha256: u.sha256, typ: typ, text: func() (store.DocText, error) { return u.text, nil }, store: u.store}
	if c.rev.basedOn > 0 {
		return s.revise(ctx, c.rev, nb)
	}
	next := withText(store.Doc{Path: path, Type: typ, Size: c.size, SHA256: u.sha256, Description: c.rev.description, Event: store.DocCreate}, u.text)
	return s.apply(ctx, change{
		op: "commit", newBytes: true, sources: c.rev.sources,
		changed: "new doc · " + typeWords(typ) + ", " + answer.Size(int(c.size)) + " · sha256 " + shortHash(u.sha256) + " · uploaded bytes verified",
		store:   u.store,
	}, next, 0)
}

// refuse is a commit that cannot go ahead because of the upload, with the
// begin call that starts again.
func (c commitArgs) refuse(code obs.Code, why string) answer.Answer {
	fix := answer.C("doc", "begin", "path", c.rev.path, "size", fmt.Sprint(c.size))
	if c.rev.basedOn > 0 {
		fix.Args = append(fix.Args, answer.Arg{Name: "based_on", Value: itoa(c.rev.basedOn)})
	}
	return answer.Answer{Refusal: &answer.Refusal{Code: code, Why: why, Fix: &fix}}
}

// uploaded is bytes a bot sent straight to storage. They are read once,
// streamed through the hash and the extraction, however often Run runs.
type uploaded struct {
	d      *deps
	id, ws string
	read1  bool
	sha256 string
	text   store.DocText
	ran    bool
}

func (u *uploaded) key() string { return blobs.UploadKey(u.ws, u.id) }

func (u *uploaded) read(ctx context.Context, size int64, typ string) error {
	if u.read1 {
		return nil
	}
	rc, _, err := u.d.blobs.Get(ctx, u.key())
	if err != nil {
		return err
	}
	defer rc.Close()
	h := sha256.New()
	counted := &counter{r: io.TeeReader(rc, h)}
	res := extract.Extract(ctx, counted, size, typ)
	if _, err := io.Copy(io.Discard, counted); err != nil {
		return obs.E(obs.StoreUnreachable, "read uploaded bytes", err)
	}
	if counted.n != size {
		return obs.E(obs.StoreUnreachable, "uploaded bytes ended early", nil)
	}
	u.sha256 = hex.EncodeToString(h.Sum(nil))
	u.text = store.DocText{Text: res.Text, HasText: res.OK, Note: res.Note}
	u.read1 = true
	return nil
}

type counter struct {
	r io.Reader
	n int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// store copies the upload to its content name.
func (u *uploaded) store(ctx context.Context) error {
	if err := u.d.blobs.Copy(ctx, u.key(), blobs.Key(u.ws, u.sha256)); err != nil {
		return err
	}
	u.ran = true
	return nil
}

// after makes sure the content blob is there once the row is accepted (the
// orphan sweep may have taken identical bytes a moment ago), then removes
// the upload, which nothing references.
func (u *uploaded) after(ctx context.Context) {
	if !u.ran {
		return
	}
	key := blobs.Key(u.ws, u.sha256)
	if _, err := u.d.blobs.Head(ctx, key); obs.CodeOf(err) == obs.NotFound {
		if err := u.d.blobs.Copy(ctx, u.key(), key); err != nil {
			reportAfter(ctx, "doc: make sure committed bytes are stored", err)
			return
		}
	} else if err != nil {
		reportAfter(ctx, "doc: check committed bytes", err)
		return
	}
	if err := u.d.blobs.Delete(ctx, u.key()); err != nil {
		reportAfter(ctx, "doc: remove a committed upload", err)
	}
}
