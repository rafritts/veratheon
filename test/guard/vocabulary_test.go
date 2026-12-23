package guard

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// forbidden are the words Veratheon does not use for its own concepts.
// Whole words, any case, plurals included.
var forbidden = regexp.MustCompile(`(?i)\b(permissions?|polic(?:y|ies)|privileges?|roles?|acls?|access[\s-]+control|guidelines?)\b`)

// instead says which word to use for each forbidden one.
var instead = map[string]string{
	"permission":     "Grant (which bot may read / write / manage what)",
	"policy":         "Rule (what must be true of stored data) or Convention (how the workspace is run)",
	"privilege":      "Grant, or rank for chief_of_staff / librarian",
	"role":           "rank (chief_of_staff, librarian), or custodian / guest",
	"acl":            "Grant",
	"access control": "Grant",
	"guideline":      "Convention",
}

// vocabularyAllowed are deliberate exceptions, keyed by file and the exact
// phrase as written (case-sensitive). Each needs a reason. Use it only for
// names Veratheon does not choose: a third-party API field (Supabase's
// "role" JWT claim), SQL syntax (CREATE POLICY), a library's identifier.
var vocabularyAllowed = map[[2]string]string{
	{"internal/guide/librarian.md", "roles"}:          "the owner's exact question to the human about Grants (VERATHEON_APP.md section 10); the one place the word is allowed",
	{"internal/mcp/enter/handoff.go", "roles"}:        "the same question, word for word, which the librarian's briefing puts on the desk for the human when there is nobody else to ask",
	{"internal/app/http.go", "Policy"}:                "standard HTTP header names (Content-Security-Policy, Referrer-Policy)",
	{"internal/app/http.go", "Access-Control"}:        "standard HTTP CORS header names (Access-Control-*)",
	{"internal/app/cloud.go", "Access-Control"}:       "standard HTTP CORS header names (Access-Control-*)",
	{"internal/app/routes.go", "Access-Control"}:      "standard HTTP CORS header names (Access-Control-*)",
	{"internal/app/static.go", "Policy"}:              "standard HTTP header name (Content-Security-Policy)",
	{"internal/mux/files/http.go", "Policy"}:          "standard HTTP header name (Content-Security-Policy)",
	{"internal/mux/peers/relay.go", "Policy"}:         "standard HTTP header names (Content-Security-Policy, Referrer-Policy)",
	{"internal/mux/peers/relay.go", "policy"}:         "standard lowercase HTTP header names (content-security-policy, referrer-policy)",
	{"internal/mux/peers/relay.go", "access-control"}: "standard lowercase HTTP CORS header prefix (access-control-)",
}

func TestVocabulary(t *testing.T) {
	r := root(t)
	var bad []string
	report := func(file string, line int, text string) {
		for _, m := range forbidden.FindAllString(text, -1) {
			if _, ok := vocabularyAllowed[[2]string{file, m}]; ok {
				continue
			}
			bad = append(bad, fmt.Sprintf("%s:%d: %q: use %s", file, line, m, suggestion(m)))
		}
	}
	for _, f := range goFiles(t) {
		if f.isTest() {
			continue
		}
		for _, cg := range f.ast.Comments {
			for _, c := range cg.List {
				report(f.rel, f.line(c.Pos()), c.Text)
			}
		}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					s = lit.Value
				}
				report(f.rel, f.line(lit.Pos()), s)
			}
			return true
		})
	}
	// Text files embedded in what bots read: guides, MCP descriptions.
	for _, dir := range []string{"internal/guide", "internal/mcp"} {
		_ = filepath.WalkDir(filepath.Join(r, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(path, ".go") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil || bytes.IndexByte(b, 0) >= 0 {
				return nil
			}
			rel, _ := filepath.Rel(r, path)
			for i, line := range strings.Split(string(b), "\n") {
				report(filepath.ToSlash(rel), i+1, line)
			}
			return nil
		})
	}
	if len(bad) > 0 {
		t.Errorf("Veratheon's words are Grant, Rule, Convention and rank (see CLAUDE.md, \"Words\").\n"+
			"Reword these, or, for a name Veratheon does not choose, add it to vocabularyAllowed with a reason:\n  %s",
			strings.Join(bad, "\n  "))
	}
	for k := range vocabularyAllowed {
		if _, err := os.Stat(filepath.Join(r, k[0])); err != nil {
			t.Logf("vocabularyAllowed names %s, which no longer exists; remove the entry", k[0])
		}
	}
}

func suggestion(word string) string {
	w := strings.ToLower(word)
	w = regexp.MustCompile(`[\s-]+`).ReplaceAllString(w, " ")
	switch {
	case strings.HasPrefix(w, "polic"):
		w = "policy"
	case w != "access control":
		w = strings.TrimSuffix(w, "s")
	}
	return instead[w]
}

// The pattern must catch what it is for and leave look-alikes alone.
func TestVocabularyPattern(t *testing.T) {
	hits := []string{"Permission denied", "the POLICY", "policies", "privileges", "a role", "Roles", "ACL", "access control", "access-control", "guideline"}
	misses := []string{"enrolled", "controller", "permissive", "rolex", "oracle", "policyholder_x"}
	for _, h := range hits {
		m := forbidden.FindString(h)
		if m == "" {
			t.Errorf("should flag %q", h)
		} else if suggestion(m) == "" {
			t.Errorf("no suggestion for %q", m)
		}
	}
	for _, m := range misses {
		if forbidden.MatchString(m) {
			t.Errorf("should not flag %q", m)
		}
	}
}
