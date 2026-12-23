package guard

import (
	"fmt"
	"go/ast"
	"strings"
	"testing"
)

// TestLoggingDiscipline: only internal/obs and cmd/ mains write output
// directly. Everything else goes through obs.
func TestLoggingDiscipline(t *testing.T) {
	var bad []string
	for _, f := range goFiles(t) {
		if f.isTest() || f.under("internal/obs") || (f.under("cmd") && f.ast.Name.Name == "main") {
			continue
		}
		imports := f.imports()
		ast.Inspect(f.ast, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fn := call.Fun.(type) {
			case *ast.Ident:
				if (fn.Name == "println" || fn.Name == "print") && fn.Obj == nil {
					bad = append(bad, fmt.Sprintf("%s:%d: builtin %s", f.rel, f.line(fn.Pos()), fn.Name))
				}
			case *ast.SelectorExpr:
				pkg, ok := fn.X.(*ast.Ident)
				if !ok || pkg.Obj != nil {
					return true
				}
				switch path := imports[pkg.Name]; {
				case path == "log" || path == "log/slog":
					bad = append(bad, fmt.Sprintf("%s:%d: %s.%s", f.rel, f.line(fn.Pos()), path, fn.Sel.Name))
				case path == "fmt" && strings.HasPrefix(fn.Sel.Name, "Print"):
					bad = append(bad, fmt.Sprintf("%s:%d: fmt.%s", f.rel, f.line(fn.Pos()), fn.Sel.Name))
				}
			}
			return true
		})
	}
	if len(bad) > 0 {
		t.Errorf("direct output outside internal/obs and cmd/ mains. Use obs.Log(ctx), obs.Event, obs.Fail "+
			"or the *obs.Call in the context (CLAUDE.md, \"Errors & Logs\"):\n  %s", strings.Join(bad, "\n  "))
	}
}

// TestNoErrorsNew: errors made under internal/ carry a code, so they are
// made with obs.E, never errors.New.
func TestNoErrorsNew(t *testing.T) {
	var bad []string
	for _, f := range goFiles(t) {
		if f.isTest() || !f.under("internal") || f.under("internal/obs") {
			continue
		}
		imports := f.imports()
		ast.Inspect(f.ast, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "New" {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Obj == nil && imports[pkg.Name] == "errors" {
				bad = append(bad, fmt.Sprintf("%s:%d", f.rel, f.line(sel.Pos())))
			}
			return true
		})
	}
	if len(bad) > 0 {
		t.Errorf("errors.New under internal/: use obs.E(code, msg, cause) with a code from internal/obs/codes.go:\n  %s",
			strings.Join(bad, "\n  "))
	}
}
