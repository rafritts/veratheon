package guard

import (
	"fmt"
	"go/ast"
	"go/token"
	"sort"
	"strings"
	"testing"
)

// An archived workspace refuses every change in one place: Service.write
// reads the archived mark in the write's own transaction before the op
// runs (internal/workspace/archived.go). That holds only while every
// change reaches the file through Service.write, and only the few ops
// that must work while archived or while deletion is requested say so.

// fileWriters are the files that may open a write on a workspace's file
// directly (a call of the form x.Write(ctx, workspace, func(ctx, conn
// *sql.Conn) error {...})).
var fileWriters = map[string]string{
	"internal/workspace/write.go":            "Service.write: the archived check runs here",
	"internal/workspace/buffer.go":           "the read trail's own flush, which keeps working while archived",
	"internal/mcp/verb/verbtest/verbtest.go": "test harness setup",
}

// passThrough are the files that may let an op through an archived
// workspace or one whose deletion was requested.
var passThrough = map[string]string{
	"internal/mcp/library/workspace.go": "library op=workspace: read the settings, bring back, request or cancel deletion",
	"internal/mcp/feedback/verb.go":     "feedback leaves the file as it was",
	"internal/mcp/enter/briefing.go":    "the briefing says the workspace's state first",
	"internal/mcp/watch/overview.go":    "the overview says the workspace's state first",
	"internal/api/copies.go":            "recording a restore that already happened",
	"internal/mcp/verb/gate.go":         "carries the flags from verb.Work to workspace.Op",
	"internal/workspace/archived.go":    "the check itself",
	"internal/workspace/deleting.go":    "the check of the deletion mark in the file",
	"internal/app/guard.go":             "the account gate reads WhileDeleting",
}

func TestEveryChangeMeetsTheArchivedCheck(t *testing.T) {
	var direct, flags []string
	for _, f := range goFiles(t) {
		if f.isTest() {
			continue
		}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Write" && len(n.Args) == 3 && takesConn(n.Args[2]) {
					if _, ok := fileWriters[f.rel]; !ok {
						direct = append(direct, fmt.Sprintf("%s:%d", f.rel, f.line(n.Pos())))
					}
				}
			case *ast.KeyValueExpr:
				if id, ok := n.Key.(*ast.Ident); ok && isPassFlag(id.Name) {
					flags = append(flags, flagUse(f, n.Pos()))
				}
			case *ast.SelectorExpr:
				if isPassFlag(n.Sel.Name) {
					flags = append(flags, flagUse(f, n.Pos()))
				}
			}
			return true
		})
	}
	sort.Strings(direct)
	if len(direct) > 0 {
		t.Errorf("a write on a workspace's file outside workspace.Service skips the archived check "+
			"(internal/workspace/archived.go). Go through Service.Do:\n  %s", strings.Join(direct, "\n  "))
	}
	var bad []string
	for _, u := range flags {
		if _, ok := passThrough[strings.SplitN(u, ":", 2)[0]]; !ok {
			bad = append(bad, u)
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Errorf("WhileArchived or WhileDeleting set outside the files allowed to. An archived workspace refuses "+
			"every change; add a file to passThrough only for an op that must work then, and say why:\n  %s", strings.Join(bad, "\n  "))
	}
}

func isPassFlag(name string) bool { return name == "WhileArchived" || name == "WhileDeleting" }

func flagUse(f srcFile, p token.Pos) string { return fmt.Sprintf("%s:%d", f.rel, f.line(p)) }

// takesConn reports whether e is a function literal with a *sql.Conn
// parameter: the shape of a write on a workspace's file.
func takesConn(e ast.Expr) bool {
	lit, ok := e.(*ast.FuncLit)
	if !ok {
		return false
	}
	for _, p := range lit.Type.Params.List {
		if star, ok := p.Type.(*ast.StarExpr); ok {
			if sel, ok := star.X.(*ast.SelectorExpr); ok && sel.Sel.Name == "Conn" {
				return true
			}
		}
	}
	return false
}
