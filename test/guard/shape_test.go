package guard

import (
	"fmt"
	"go/ast"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// dumpingGrounds are package names that say nothing about the one job a
// package does.
var dumpingGrounds = map[string]bool{"util": true, "utils": true, "common": true, "helpers": true, "misc": true, "shared": true}

func TestNoDumpingGroundPackages(t *testing.T) {
	r := root(t)
	var bad []string
	_ = filepath.WalkDir(r, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || path == r {
			return nil
		}
		if skipDirs[d.Name()] {
			return filepath.SkipDir
		}
		if dumpingGrounds[strings.ToLower(d.Name())] {
			rel, _ := filepath.Rel(r, path)
			bad = append(bad, filepath.ToSlash(rel))
		}
		return nil
	})
	if len(bad) > 0 {
		t.Errorf("a package does one job; name it after that job and move the code there (CLAUDE.md, \"Code shape\"):\n  %s",
			strings.Join(bad, "\n  "))
	}
}

var snakeCase = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// TestCodes: every obs.Code is snake_case and unique, and codes are
// declared only in internal/obs.
func TestCodes(t *testing.T) {
	seen := map[string]string{} // value -> constant
	var bad []string
	n := 0
	for _, f := range goFiles(t) {
		if f.isTest() {
			continue
		}
		inObs := f.under("internal/obs")
		for _, decl := range f.ast.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				switch {
				case inObs && isIdent(vs.Type, "Code"):
				case isSelector(vs.Type, "obs", "Code"):
					bad = append(bad, fmt.Sprintf("%s:%d: codes are declared in internal/obs/codes.go only", f.rel, f.line(vs.Pos())))
					continue
				default:
					continue
				}
				for i, name := range vs.Names {
					if i >= len(vs.Values) {
						bad = append(bad, fmt.Sprintf("%s: %s has no explicit value", f.rel, name.Name))
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						bad = append(bad, fmt.Sprintf("%s: %s is not a string literal", f.rel, name.Name))
						continue
					}
					v, _ := strconv.Unquote(lit.Value)
					n++
					if !snakeCase.MatchString(v) {
						bad = append(bad, fmt.Sprintf("%s: %s = %q is not snake_case", f.rel, name.Name, v))
					}
					if prev, dup := seen[v]; dup {
						bad = append(bad, fmt.Sprintf("%s: %s = %q duplicates %s", f.rel, name.Name, v, prev))
					}
					seen[v] = name.Name
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("found no obs.Code constants; the scan is broken")
	}
	if len(bad) > 0 {
		t.Errorf("obs codes:\n  %s", strings.Join(bad, "\n  "))
	}
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

func isSelector(e ast.Expr, pkg, name string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == name && isIdent(sel.X, pkg)
}
