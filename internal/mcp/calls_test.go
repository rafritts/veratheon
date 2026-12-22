package mcp

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/doc"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

func TestUnknownCalls(t *testing.T) {
	path, body := verb.Arg{Name: "path"}, verb.Arg{Name: "body"}
	verbs := []verb.Verb{
		{Name: "note", Ops: []verb.Op{{Name: "read", Args: []verb.Arg{path}}, {Name: "write", Args: []verb.Arg{path, body}}}},
		{Name: "look", DefaultOp: "show", Ops: []verb.Op{{Name: "show", Args: []verb.Arg{{Name: "at"}}}}},
	}
	for _, c := range []struct {
		name, text string
		want       []string
	}{
		{"known calls", "  next:       note op=read path=a · note op=help", nil},
		{"quoted value", `  fix:     note op=write path="a b" body="x = y · z"`, nil},
		{"quoted value then a bad call", `next: note op=write body="a · \"b\" · c" · note op=burn`, []string{"note op=burn: note has no op burn"}},
		{"words, not a call", "  fix:     send the same call again, with the same request_id\n  undo:       none: a PAT is withdrawn only by evicting its holder", nil},
		{"other lines", "did: desk op=file\nnote op=nothing", nil},
		{"unknown verb", `  fix:     desk op=file ask="write on general/"`, []string{`desk op=file ask="write on general/": no verb desk`}},
		{"unknown op", "next:   note op=read · note op=burn", []string{"note op=burn: note has no op burn"}},
		{"unknown argument", "next:   note op=read pth=a", []string{"note op=read pth=a: note op=read takes no argument pth"}},
		{"universal arguments and help", "next:   note op=write body=x why=y dry_run=true · note op=help about=read", nil},
		{"the default op", "next:   look at=@x · look atx=@x", []string{"look atx=@x: look op=show takes no argument atx"}},
		{"no op where one is needed", "next:   note path=a", []string{"note path=a: note needs an op"}},
	} {
		if got := UnknownCalls(verbs, c.text); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// literalCall finds a call built with a literal verb and op, as
// answer.C("note", "read", ...) or answer.Call{Verb: "note", Op: "read"}.
var literalCall = regexp.MustCompile(`\bC\("([a-z_]+)",\s*"([a-z_]+)"|Call\{Verb:\s*"([a-z_]+)",\s*Op:\s*"([a-z_]+)"`)

// Every call any package builds from a literal verb and op names one the
// registry has. Calls built from variables are covered by the end-to-end
// tests, which run UnknownCalls on every answer.
func TestEveryLiteralCallIsRegistered(t *testing.T) {
	s, err := identity.NewPATSigner([]byte("names only; this signer never signs a PAT"))
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]verb.Verb{}
	for _, v := range Verbs(s, library.Config{}, doc.Config{}) {
		byName[v.Name] = v
	}
	root := filepath.Join("..", "..")
	err = filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(src), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			for _, m := range literalCall.FindAllStringSubmatch(line, -1) {
				name, op := m[1]+m[3], m[2]+m[4]
				v, found := byName[name]
				if !found {
					t.Errorf("%s:%d: a call to verb %s, which does not exist", path, i+1, name)
					continue
				}
				if _, found := v.Find(op); !found && op != helpOp {
					t.Errorf("%s:%d: a call to %s op=%s, which does not exist", path, i+1, name, op)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
