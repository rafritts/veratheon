package guard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// skipDirs are never scanned: build output, local state, other tools' trees.
var skipDirs = map[string]bool{".git": true, ".next": true, ".vercel": true, "bin": true, "var": true, "node_modules": true, "vendor": true, "testdata": true}

// root is the repo root: the nearest directory above this one with go.mod.
func root(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test directory")
		}
		dir = parent
	}
}

// srcFile is one parsed Go file, with its path relative to the repo root.
type srcFile struct {
	rel  string
	fset *token.FileSet
	ast  *ast.File
}

func (f srcFile) isTest() bool { return strings.HasSuffix(f.rel, "_test.go") }

// under reports whether the file is inside dir (a slash path from the root).
func (f srcFile) under(dir string) bool { return strings.HasPrefix(f.rel, dir+"/") }

func (f srcFile) line(p token.Pos) int { return f.fset.Position(p).Line }

// imports maps the local name of each import to its path.
func (f srcFile) imports() map[string]string {
	m := map[string]string{}
	for _, imp := range f.ast.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		name := path[strings.LastIndex(path, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		m[name] = path
	}
	return m
}

// goFiles parses every Go file in the repo, comments included.
func goFiles(t *testing.T) []srcFile {
	t.Helper()
	r := root(t)
	var out []srcFile
	err := filepath.WalkDir(r, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != r && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(r, path)
		out = append(out, srcFile{rel: filepath.ToSlash(rel), fset: fset, ast: f})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatal("found no Go files; the walk is broken")
	}
	return out
}
