package record

import (
	"bytes"
	"context"
	"regexp"
	"testing"

	"github.com/rafritts/veratheon/internal/blobs"
	"github.com/rafritts/veratheon/internal/blobs/memblobs"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/workspace"
)

// Helpers for the routes that carry files, and for the library ops record
// provides.

var fileInText = regexp.MustCompile(`file=(u[0-9a-f]{24})`)

var changeInText = regexp.MustCompile(`record op=undo change=(c[0-9]+)`)

// withFiles gives the env's record verb blob storage in memory.
func (e *env) withFiles() *memblobs.Store {
	b := memblobs.New()
	e.verb = NewWithFiles(verbtest.ConfirmKey, b)
	return b
}

// upload sends data where the answer's upload address points, as a bot's
// PUT would, and returns the upload id.
func (e *env) upload(b *memblobs.Store, a answer.Answer, data []byte) string {
	e.t.Helper()
	m := fileInText.FindStringSubmatch(a.Render())
	if m == nil {
		e.t.Fatalf("no upload id in:\n%s", a.Render())
	}
	if err := b.Put(context.Background(), blobs.UploadKey(wsID, m[1]), bytes.NewReader(data), int64(len(data)), "text/plain"); err != nil {
		e.t.Fatal(err)
	}
	return m[1]
}

// changeOf is the change id the status block's undo line names.
func changeOf(t *testing.T, a answer.Answer) string {
	t.Helper()
	m := changeInText.FindStringSubmatch(a.Render())
	if m == nil {
		t.Fatalf("no undo change in:\n%s", a.Render())
	}
	return m[1]
}

// library runs one of the library ops record provides.
func (e *env) library(o verb.Op, cred workspace.Credential, args verb.Args) answer.Answer {
	e.t.Helper()
	return e.run(e.a, cred, "library", o, args)
}

// historyOp is library op=describe table= history= as the library verb
// builds it.
var historySetOp = verb.Op{Name: "describe", Mutates: true, Args: []verb.Arg{{Name: "table"}, {Name: "history"}},
	Build: func(args verb.Args) (verb.Work, error) {
		t, _ := args.String("table")
		h, _ := args.String("history")
		return verb.Work{Target: t, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return SetHistory(ctx, tx, t, h == "on")
		}}, nil
	}}

func (e *env) ok(a answer.Answer) answer.Answer {
	e.t.Helper()
	want(e.t, a, obs.OK)
	return a
}
