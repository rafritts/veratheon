package doc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/blobs/memblobs"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// maxAnswerBytes is the most text any doc answer may be: a read carries up
// to limits.ReadBytes of text, everything else is far smaller.
const maxAnswerBytes = 8<<10 + 4<<10

// env is a World with a blob store served over HTTP, the doc verb over it,
// and the bots most tests need.
type env struct {
	*verbtest.World
	blobs          *memblobs.Store
	srv            *httptest.Server
	verb           verb.Verb
	sales, finance workspace.Credential
}

func newEnv(t *testing.T) *env {
	w := verbtest.New(t)
	b := memblobs.New()
	b.SetClock(w.Clock.Now)
	srv := httptest.NewServer(b.Handler())
	t.Cleanup(srv.Close)
	b.SetBase(srv.URL)
	return &env{World: w, blobs: b, srv: srv, verb: New(Config{Blobs: b}),
		sales:   w.Redeem("sales-bot", store.KindBot, store.RankWorking),
		finance: w.Redeem("finance-bot", store.KindBot, store.RankWorking),
	}
}

// do runs a doc op as the door does, After included, holds the answer to
// the size budget and checks that every call it offers exists.
func (e *env) do(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	e.T.Helper()
	o, ok := e.verb.Find(op)
	if !ok {
		e.T.Fatalf("doc has no op %q", op)
	}
	req := workspace.Request{WorkspaceID: verbtest.WorkspaceID, Credential: cred, Verb: "doc", Op: op}
	clean := verb.Args{}
	for k, v := range args {
		clean[k] = v
	}
	if d, _ := clean.Bool("dry_run"); d {
		req.DryRun = true
	}
	req.Why, _ = clean.String("why")
	delete(clean, "dry_run")
	delete(clean, "why")
	if unknown := clean.Unknown(o.Args); len(unknown) > 0 {
		e.T.Fatalf("doc op=%s: undeclared arguments %v", op, unknown)
	}
	work, err := o.Build(clean)
	var a answer.Answer
	if err != nil {
		a = verbtest.BuildRefusal(err)
	} else {
		req.Target = work.Target
		a = e.A.Svc.Do(context.Background(), req, workspace.Op{Mutates: o.Mutates || work.Mutates, Run: verb.Gated(e.verb, o, work.Run), After: work.After})
	}
	if n := len(a.Render()); n > maxAnswerBytes {
		e.T.Errorf("doc op=%s answered %d bytes, over the %d budget", op, n, maxAnswerBytes)
	}
	for _, line := range strings.Split(a.Render(), "\n") {
		for _, c := range offered.FindAllStringSubmatch(line, -1) {
			if c[1] == "doc" {
				if _, ok := e.verb.Find(c[2]); !ok {
					e.T.Errorf("doc op=%s offers doc op=%s, which does not exist", op, c[2])
				}
			}
		}
	}
	return a
}

var offered = regexp.MustCompile(`\b([a-z]+) op=([a-z]+)`)

func (e *env) ok(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	e.T.Helper()
	a := e.do(cred, op, args)
	verbtest.Want(e.T, a, obs.OK)
	return a
}

func (e *env) doc(path string) store.Doc {
	e.T.Helper()
	return verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) (store.Doc, error) {
		return store.DocByPath(ctx, conn, path)
	})
}

func b64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

func sha(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// put uploads bytes to a signed address the way a bot's curl does.
func (e *env) put(url, typ string, data []byte) int {
	e.T.Helper()
	req, _ := http.NewRequest(http.MethodPut, url, strings.NewReader(string(data)))
	req.Header.Set("Content-Type", typ)
	resp, err := e.srv.Client().Do(req)
	if err != nil {
		e.T.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// get downloads from a signed address.
func (e *env) get(url string) ([]byte, http.Header) {
	e.T.Helper()
	resp, err := e.srv.Client().Get(url)
	if err != nil {
		e.T.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		e.T.Fatalf("download: http %d", resp.StatusCode)
	}
	b, _ := io.ReadAll(resp.Body)
	return b, resp.Header
}

var (
	urlIn    = regexp.MustCompile(`http://127\.0\.0\.1:\d+/\S+?token=[0-9a-f]+[^\s']*`)
	uploadIn = regexp.MustCompile(`\bu[0-9a-f]{24}\b`)
)

// signed returns the first signed address in an answer.
func signed(t *testing.T, text string) string {
	t.Helper()
	m := urlIn.FindString(text)
	if m == "" {
		t.Fatalf("no address in:\n%s", text)
	}
	return m
}

func scrub(s string) string {
	s = urlIn.ReplaceAllString(s, "<SIGNED-URL>")
	s = uploadIn.ReplaceAllString(s, "u<UPLOAD-ID>")
	return verbtest.Scrub(s)
}

func golden(t *testing.T, name, text string) {
	t.Helper()
	got := scrub(text) + "\n"
	path := filepath.Join("testdata", name+".golden")
	if *update {
		_ = os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (run with -update to create it)", path, err)
	}
	if string(want) != got {
		t.Errorf("%s differs (run with -update to accept):\n--- want\n%s\n--- got\n%s", name, want, got)
	}
}
