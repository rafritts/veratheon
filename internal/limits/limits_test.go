package limits

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every limit has a unique key, a scope, a unit and a positive value.
func TestAllIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range All() {
		if l.Key == "" || seen[l.Key] || l.Scope == "" || l.Unit == "" || l.Value <= 0 || l.What == "" {
			t.Errorf("malformed or repeated: %+v", l)
		}
		seen[l.Key] = true
	}
}

// Every constant here is used by the code that enforces it, outside this
// package: a limit stated on the page but enforced by a literal somewhere
// else would drift the day one of them changed.
func TestEveryConstantIsEnforcedFromHere(t *testing.T) {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "limits.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, s := range g.Specs {
			for _, n := range s.(*ast.ValueSpec).Names {
				if n.IsExported() && !isEnum(n.Name) {
					names = append(names, n.Name)
				}
			}
		}
	}
	var src strings.Builder
	root := filepath.Join("..")
	err = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.Contains(p, string(filepath.Separator)+"limits"+string(filepath.Separator)) {
			return nil
		}
		b, err := os.ReadFile(p)
		src.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	all := src.String()
	for _, n := range names {
		if !regexp.MustCompile(`\blimits\.` + n + `\b`).MatchString(all) {
			t.Errorf("limits.%s is stated on the page but no enforcing code uses it", n)
		}
	}
	if len(names) < 25 {
		t.Fatalf("only %d constants found; the parse is wrong", len(names))
	}
}

// isEnum is the Scope and Unit values, which are words, not limits.
func isEnum(name string) bool {
	switch name {
	case "Call", "Upload", "Change", "Load", "Doc", "Search", "Bytes", "Count", "Seconds", "Minutes":
		return true
	}
	return false
}
