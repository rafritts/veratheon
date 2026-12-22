package answer

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// The example in VERATHEON_APP.md, "The status block", character for character.
const docExample = `── veratheon ───────────────────────────────────
  did:        note edit  finance/reports/q3-summary  (version 7)
  where:      area finance-reports · custodian finance-bot
  changed:    2 of 2 replacements applied · 3 lines added, 1 removed
  checked:    Rules: 2 checked, ok · references: 4 ok · sources: 2 declared
  recent:     sales-bot changed this note 4 minutes ago (version 6)
  undo:       note op=undo path=finance/reports/q3-summary
  next:       note op=history path=finance/reports/q3-summary · comment op=done id=c41
────────────────────────────────────────────────`

func TestStatusBlockMatchesTheDocumentedShape(t *testing.T) {
	var checks Checks
	checks.Add("Rules", "2 checked, ok")
	checks.Add("references", "4 ok")
	checks.Add("sources", "2 declared")
	undo := C("note", "undo", "path", "finance/reports/q3-summary")
	a := Answer{
		Status: &Status{
			Did:     "note edit  finance/reports/q3-summary  (version 7)",
			Where:   "area finance-reports · custodian finance-bot",
			Changed: "2 of 2 replacements applied · 3 lines added, 1 removed",
			Checked: checks,
			Recent:  "sales-bot changed this note 4 minutes ago (version 6)",
			Undo:    &undo,
		},
		Next: []Call{
			C("note", "history", "path", "finance/reports/q3-summary"),
			C("comment", "done", "id", "c41"),
		},
	}
	if got := a.Render(); got != docExample {
		t.Fatalf("status block drifted from the documented shape:\n%s", got)
	}
	if a.Render() != a.Render() {
		t.Fatal("rendering must be deterministic")
	}
}

func TestAChangeNeverLooksCleanBySilence(t *testing.T) {
	got := Answer{Status: &Status{Did: "note write x"}}.Render()
	if !strings.Contains(got, "checked:    nothing was checked") {
		t.Fatalf("an empty checked line must say so:\n%s", got)
	}
	if !strings.Contains(got, "undo:       this change cannot be undone") {
		t.Fatalf("a missing undo must say so:\n%s", got)
	}
}

func TestNextIsCappedAtFive(t *testing.T) {
	var next []Call
	for _, p := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		next = append(next, C("look", "", "at", p))
	}
	got := Answer{Body: "x", Next: next}.Render()
	if strings.Count(got, "look at=") != MaxNext {
		t.Fatalf("want %d next calls:\n%s", MaxNext, got)
	}
}

func TestRefusalCarriesItsFix(t *testing.T) {
	fix := C("desk", "file", "ask", "write on finance/reports/", "why", "to file the Q3 summary")
	a := Answer{Refusal: &Refusal{Code: obs.NoWriteGrant, Missing: "write on finance/reports/", Fix: &fix}}
	got := a.Render()
	for _, want := range []string{
		"refused (no_write_grant): You do not have the Grant to write here.",
		"missing: write on finance/reports/",
		`fix:     desk op=file ask="write on finance/reports/" why="to file the Q3 summary"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	retry := Answer{Refusal: Refuse(obs.E(obs.WorkspaceBusy, "busy", nil))}.Render()
	if !strings.Contains(retry, "send the same call again") {
		t.Errorf("a retryable refusal must say to retry:\n%s", retry)
	}
}

func TestReadTailAndStale(t *testing.T) {
	got := Answer{Body: "the note", Where: "area general", Stale: true, Next: []Call{C("note", "history", "path", "a b")}}.Render()
	if !strings.HasPrefix(got, "may be out of date") {
		t.Errorf("stale notice must come first:\n%s", got)
	}
	if !strings.HasSuffix(got, `next:   note op=history path="a b"`) {
		t.Errorf("unexpected tail:\n%s", got)
	}
}

// Every code declared in obs has a sentence, and no sentence uses a word
// that is not one of ours.
func TestEveryCodeIsExplainedInOurWords(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "../../obs/codes.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || len(spec.Values) != 1 {
			return true
		}
		lit, ok := spec.Values[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		code := obs.Code(strings.Trim(lit.Value, `"`))
		seen++
		if _, ok := explanations[code]; !ok {
			t.Errorf("code %q has no sentence in explanations", code)
		}
		return true
	})
	if seen < 20 {
		t.Fatalf("found only %d codes; the scan is broken", seen)
	}
	for code, s := range explanations {
		low := strings.ToLower(s)
		for _, banned := range []string{"permission", "policy", "policies", "privilege", "role", "access control", "guideline"} {
			if strings.Contains(low, banned) {
				t.Errorf("%s: sentence uses %q", code, banned)
			}
		}
	}
}

func TestAMissingGrantSaysWhatIsHeldAndHowToAsk(t *testing.T) {
	a := Answer{Refusal: &Refusal{
		Code: obs.NoWriteGrant, Missing: "write on resumes/", Have: "read, through group cs-reps",
		Custodian: "resume-bot", Ask: "ask the librarian for write on resumes/",
	}}
	want := "refused (no_write_grant): You do not have the Grant to write here.\n" +
		"  missing: write on resumes/\n" +
		"  you have: read, through group cs-reps\n" +
		"  custodian: resume-bot\n" +
		"  to ask:  ask the librarian for write on resumes/"
	if got := a.Render(); got != want {
		t.Fatalf("got:\n%s", got)
	}
}

func TestNoUndoSaysWhy(t *testing.T) {
	got := Answer{Status: &Status{Did: "note write x", NoUndo: "nothing to restore: this created the note"}}.Render()
	if !strings.Contains(got, "undo:       nothing to restore: this created the note") {
		t.Fatalf("%s", got)
	}
}

// A call holding a placeholder is a shape, shown apart from the calls that
// can be sent as they are, on next: and in a fix: a bot could not tell a
// next: call holding … from one it could send as written.
func TestShapesAreShownApartFromReadyCalls(t *testing.T) {
	a := Answer{Body: "x", Next: []Call{
		C("note", "read", "path", "general/plan"),
		C("note", "write", "path", "general/plan", "body", "…"),
		C("record", "load", "table", "t", "size", "<the file's size in bytes>"),
		C("look", "at", "at", "general/"),
	}}
	got := a.Render()
	want := "next:   note op=read path=general/plan · look op=at at=general/\n" +
		"fill in: note op=write path=general/plan body=… · record op=load table=t size=\"<the file's size in bytes>\"  (replace each … or <…> first)"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("got:\n%s\nwant suffix:\n%s", got, want)
	}
	st := Answer{Status: &Status{Did: "d", Checked: Checks{"x: y"}}, Next: []Call{C("note", "write", "body", "…")}}
	if r := st.Render(); strings.Contains(r, "next:") || !strings.Contains(r, "  fill in:    note op=write body=…") {
		t.Fatalf("status block:\n%s", r)
	}
	fix := C("desk", "file", "ask", "a", "why", "…")
	r := Answer{Refusal: &Refusal{Code: obs.NoReadGrant, Why: "w", Fix: &fix}}
	if !strings.Contains(r.Render(), "fix:     desk op=file ask=a why=…  (replace each … or <…> first)") {
		t.Fatalf("fix:\n%s", r.Render())
	}
}

// A list or object value is written as the JSON a bot sends, never as an
// escaped string.
func TestJSONValuesAreWrittenAsSent(t *testing.T) {
	c := C("note", "edit", "path", "general/plan", "edits", `[{"old": "Ship on Friday.", "new": "Ship on Monday."}]`)
	if got, want := c.String(), `note op=edit path=general/plan edits=[{"old": "Ship on Friday.", "new": "Ship on Monday."}]`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := C("note", "write", "title", "[draft] plan").String(); got != `note op=write title="[draft] plan"` {
		t.Fatalf("a non-JSON value in brackets: %s", got)
	}
	// A list cut short with a bare … is still the list, not a quoted
	// string: a take of four items printed its list escaped in quotes.
	for v, want := range map[string]string{
		`[{"id":1,"result":"…"},…]`:         `items=[{"id":1,"result":"…"},…]`,
		`[{"id":1,"result":"…"}]`:           `items=[{"id":1,"result":"…"}]`,
		`[…]`:                               `items=[…]`,
		`[{"id":1,"result":"a \"q\" …"},…]`: `items=[{"id":1,"result":"a \"q\" …"},…]`,
		`[draft …] plan`:                    `items="[draft …] plan"`,
	} {
		if got := C("queue", "finish", "items", v).String(); got != "queue op=finish "+want {
			t.Errorf("%s rendered %s", v, got)
		}
	}
}

func TestDataSurvivesAJSONRoundTripAndIsNeverRendered(t *testing.T) {
	type facts struct {
		ID   string
		Rows []int
	}
	undo := C("note", "undo", "path", "general/one")
	plain := Answer{
		Body:   "done",
		Status: &Status{Did: "note write general/one (version 1)", Changed: "1 line added", Undo: &undo},
		Next:   []Call{C("note", "read", "path", "general/one")},
	}
	with, err := plain.WithData(facts{ID: "ch1", Rows: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	if with.Render() != plain.Render() {
		t.Fatalf("Data changed the text:\n%s\n---\n%s", with.Render(), plain.Render())
	}
	b, err := json.Marshal(with)
	if err != nil {
		t.Fatal(err)
	}
	var back Answer
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	got, ok, err := DataOf[facts](back)
	if err != nil || !ok || got.ID != "ch1" || len(got.Rows) != 2 {
		t.Fatalf("got %+v ok=%v err=%v", got, ok, err)
	}
	if back.Render() != plain.Render() {
		t.Fatal("a stored answer must render the same")
	}
	if _, ok, err := DataOf[facts](plain); ok || err != nil {
		t.Fatalf("an answer with no Data: ok=%v err=%v", ok, err)
	}
	if b, _ := json.Marshal(plain); strings.Contains(string(b), "Data") {
		t.Fatalf("an answer with no Data stores none: %s", b)
	}
	if _, err := plain.WithData(func() {}); obs.CodeOf(err) != obs.Internal {
		t.Fatalf("a value JSON cannot carry: %v", err)
	}
}
