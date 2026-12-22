package doc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

func beginOp(d *deps) verb.Op {
	return verb.Op{
		Name: "begin",
		Summary: "Start filing a file too large to send inline: returns an address to upload the bytes to with one plain HTTP PUT, " +
			"and the doc op=commit call that files it. Nothing is filed until commit.",
		Args: []verb.Arg{
			{Name: "path", Type: verb.String, Summary: "Where the doc will live: letters, digits, - _ . and /, at most 512 bytes. Leave it out to file in your home folder."},
			{Name: "size", Type: verb.Integer, Required: true, Summary: "The file's size in bytes."},
			typeArg,
			{Name: "description", Type: verb.String, Summary: "What the doc is, at most 2000 bytes; carried into the commit call, and names the file when no path is given."},
			{Name: "based_on", Type: verb.Integer, Summary: "To revise: the version you read."},
		},
		Build: func(args verb.Args) (verb.Work, error) { return buildBegin(d, args) },
	}
}

type beginArgs struct {
	path, typ, description string
	size                   int64
	basedOn                int
}

func buildBegin(d *deps, args verb.Args) (verb.Work, error) {
	var b beginArgs
	var err error
	if b.path, err = optPath(args); err != nil {
		return verb.Work{}, err
	}
	size, err := args.Int("size", 0)
	if err != nil {
		return verb.Work{}, err
	}
	if size < 1 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument size is required: the file's size in bytes", nil)
	}
	if int64(size) > d.maxBytes {
		return verb.Work{}, obs.Ef(obs.TooLarge, nil, "argument size is over %d bytes, the largest doc Veratheon takes", d.maxBytes)
	}
	b.size = int64(size)
	if b.typ, err = optType(args); err != nil {
		return verb.Work{}, err
	}
	if b.description, _, err = optDescription(args); err != nil {
		return verb.Work{}, err
	}
	if b.basedOn, err = args.Int("based_on", 0); err != nil {
		return verb.Work{}, err
	}
	if b.basedOn < 0 || (b.basedOn > 0 && b.path == "") {
		return verb.Work{}, obs.E(obs.BadRequest, "argument based_on needs the path of the doc to revise", nil)
	}
	target := b.path
	if target == "" {
		target = "(home folder)"
	}
	return verb.Work{Target: target, Outside: true, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runBegin(ctx, tx, d, b)
	}}, nil
}

func runBegin(ctx context.Context, tx *workspace.Tx, d *deps, b beginArgs) (answer.Answer, error) {
	s, err := newSession(ctx, tx, "", retry{})
	if err != nil {
		return answer.Answer{}, err
	}
	if b.typ == "" {
		b.typ = typeFor(b.path, nil)
	}
	if b.path == "" {
		var refusal *answer.Answer
		if b.path, refusal, err = s.homePath(ctx, b.description, b.typ); err != nil || refusal != nil {
			return derefAnswer(refusal), err
		}
	}
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Write, grants.Item(b.path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	if b.basedOn == 0 {
		if taken, err := s.pathTaken(ctx, b.path, 0); err != nil || taken != nil {
			return derefAnswer(taken), err
		}
	} else {
		cur, found, err := load(ctx, tx, b.path)
		if err != nil {
			return answer.Answer{}, err
		}
		if !found {
			return noSuchDoc(ctx, s, b.path, func(c string) answer.Call { return answer.C("doc", "status", "path", c) })
		}
		if moved, err := s.movedOn(ctx, cur, b.basedOn, "begun"); err != nil || moved != nil {
			return derefAnswer(moved), err
		}
	}
	id := newUploadID()
	up, err := d.blobs.SignPut(ctx, blobs.UploadKey(tx.WorkspaceID, id), b.size, b.typ, uploadLasts)
	if err != nil {
		return answer.Answer{}, err
	}
	commit := b.commitCall(id)
	var w strings.Builder
	fmt.Fprintf(&w, "upload address for %s: %s, %s (%d bytes), valid until %s\n", b.path, typeWords(b.typ), answer.Size(int(b.size)), b.size,
		up.Expires.UTC().Format("2006-01-02 15:04 UTC"))
	w.WriteString("Send the bytes in one request, exactly as below, then commit. Nothing is filed until commit.\n\n")
	fmt.Fprintf(&w, "  method:  %s\n  url:     %s\n", up.Method, up.URL)
	curl := "curl -sS -X " + up.Method
	for _, h := range up.Headers {
		fmt.Fprintf(&w, "  header:  %s: %s\n", h[0], h[1])
		curl += " -H '" + h[0] + ": " + h[1] + "'"
	}
	fmt.Fprintf(&w, "  body:    the file's raw bytes, exactly %d of them (not base64)\n\n", b.size)
	fmt.Fprintf(&w, "  %s --data-binary @%s '%s'\n\n", curl, path.Base(b.path), up.URL)
	w.WriteString("then file it: " + commit.String())
	pl, err := locate.Path(ctx, tx, s.people, b.path)
	if err != nil {
		return answer.Answer{}, err
	}
	return answer.Answer{Body: w.String(), Where: pl.String(), Next: []answer.Call{commit}}.WithData(
		Upload{ID: id, Path: b.path, Type: b.typ, Method: up.Method, URL: up.URL, Headers: up.Headers, Expires: up.Expires})
}

// Upload is the address op=begin handed out, as the Data of its answer,
// for the human's page, which sends the bytes itself rather than reading
// the answer a bot reads.
type Upload struct {
	ID      string // what op=commit takes as upload
	Path    string // where the doc will be filed
	Type    string
	Method  string
	URL     string
	Headers [][2]string
	Expires time.Time
}

// commitCall is the call that files what is uploaded under id.
func (b beginArgs) commitCall(id string) answer.Call {
	pairs := []string{"upload", id, "path", b.path, "size", fmt.Sprint(b.size), "type", b.typ}
	if b.basedOn > 0 {
		pairs = append(pairs, "based_on", itoa(b.basedOn))
	}
	if b.description != "" {
		pairs = append(pairs, "description", b.description)
	}
	return answer.C("doc", "commit", pairs...)
}

func newUploadID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "u" + hex.EncodeToString(b)
}
