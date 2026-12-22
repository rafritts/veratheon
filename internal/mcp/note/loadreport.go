package note

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
)

// maxExamples is how many examples of each kind of problem a load names.
const maxExamples = 5

// loadReport is what reading and checking a load found: the preview a dry
// run shows, the refusal a blocked load gives, and the block of a kept one.
type loadReport struct {
	read       int // lines that hold a note, read or not
	bad        []string
	dups       []string
	noGrant    []string
	grant      *answer.Refusal // the first missing Grant, in full
	clashes    []string
	unresolved []string
	refs       int // references found, resolved or not
	skipped    int // references past the per-note check limit
	broken     []brokenRule
	checked    int // Rule checks made, one per Rule per note

	folders   []string
	counts    map[string]int // notes per folder
	areas     []string
	byArea    map[string]int
	custodian string // when every note is in one area

	bytes, lines, sources int
}

// brokenRule is one Rule a load would break, with the notes that break it.
type brokenRule struct {
	rule  rules.Rule
	wrong string
	notes []string
}

func (r *loadReport) rule(res rules.Result, it loadItem) {
	for i := range r.broken {
		if r.broken[i].rule.ID == res.Rule.ID {
			r.broken[i].notes = append(r.broken[i].notes, fmt.Sprintf("line %d: %s", it.line, it.path))
			return
		}
	}
	r.broken = append(r.broken, brokenRule{rule: res.Rule, wrong: res.Wrong, notes: []string{fmt.Sprintf("line %d: %s", it.line, it.path)}})
}

// blocked says the load must be refused whole.
func (r *loadReport) blocked(declare string) bool {
	return len(r.bad)+len(r.dups)+len(r.noGrant)+len(r.clashes) > 0 || (len(r.broken) > 0 && declare == "")
}

// examples is "3: a · b · c" with at most maxExamples shown.
func examples(list []string) string {
	shown := list
	more := ""
	if len(shown) > maxExamples {
		shown = shown[:maxExamples]
		more = fmt.Sprintf(" · and %d more", len(list)-maxExamples)
	}
	return fmt.Sprintf("%d: %s%s", len(list), strings.Join(shown, " · "), more)
}

// findings is every kind of problem, one line each, for the refusal and
// the dry run.
func (r *loadReport) findings(declare string) []string {
	var out []string
	add := func(label string, list []string) {
		if len(list) > 0 {
			out = append(out, label+" "+examples(list))
		}
	}
	add("lines that cannot be filed (over a limit or malformed)", r.bad)
	add("paths sent twice", r.dups)
	add("paths where a note already exists (a load only creates notes; replace one with note op=write)", r.clashes)
	add("paths you hold no write Grant on", r.noGrant)
	for _, b := range r.broken {
		label := fmt.Sprintf("Rule %d on %s (%s), %s; notes that break it", b.rule.ID, b.rule.On, b.rule.Requires(), strings.TrimSuffix(b.wrong, "."))
		if declare != "" {
			label = fmt.Sprintf("Rule %d on %s broken on purpose (declared); notes", b.rule.ID, b.rule.On)
		}
		add(label, b.notes)
	}
	return out
}

func (r *loadReport) refsLine() string {
	if r.refs == 0 {
		return "none in the text"
	}
	s := fmt.Sprintf("%d found, %d resolve", r.refs, r.refs-len(r.unresolved))
	if len(r.unresolved) > 0 {
		s += "; not resolving (kept as written, as a write keeps them) " + examples(r.unresolved)
	}
	if r.skipped > 0 {
		s += fmt.Sprintf("; %d more not checked (past %d in one note)", r.skipped, limits.RefsChecked)
	}
	return s
}

func (r *loadReport) areaLine() string {
	parts := make([]string, 0, len(r.areas))
	for _, a := range r.areas {
		parts = append(parts, fmt.Sprintf("%s %d", a, r.byArea[a]))
	}
	return strings.Join(parts, " · ")
}

// refusal is the answer to a load that cannot be kept: every kind of
// problem found, with examples, and the call that fixes the commonest.
func (r *loadReport) refusal(s *session, l loadArgs) answer.Answer {
	lead := "Nothing was filed: a load is all or nothing, and "
	if s.tx.DryRun {
		lead = "dry run: nothing was filed. As sent, the load would be refused: a load is all or nothing, and "
	}
	f := r.findings(l.declare)
	why := lead + fmt.Sprintf("%d of the file's %d notes cannot go in as they are.", r.problemNotes(l.declare), r.read)
	ref := &answer.Refusal{Code: obs.BadRequest, Why: why}
	fix := l.begin()
	switch {
	case len(r.bad)+len(r.dups)+len(r.clashes) > 0:
		ref.Fix = &fix
	case len(r.noGrant) > 0:
		ref.Code, ref.Missing, ref.Have, ref.Custodian, ref.Fix = r.grant.Code, r.grant.Missing, r.grant.Have, r.grant.Custodian, r.grant.Fix
	case len(r.broken) > 0:
		ref.Code = obs.RuleBroken
		var missing []string
		for _, b := range r.broken {
			missing = append(missing, fmt.Sprintf("Rule %d on %s (%s)", b.rule.ID, b.rule.On, b.rule.Kind))
		}
		ref.Missing = strings.Join(missing, "; ")
		declare := s.again.with("declare", "<why these notes must break the Rule>")
		ref.Fix = &declare
	}
	var b strings.Builder
	b.WriteString(strings.Join(f, "\n"))
	fmt.Fprintf(&b, "\nnotes per area: %s\nnotes per folder: %s\nreferences: %s",
		r.areaLine(), folderList(r.counts, r.folders), r.refsLine())
	b.WriteString("\nCorrect the file, upload it again and load it; a dry run checks it first.")
	return answer.Answer{Refusal: ref, Body: b.String()}
}

// problemNotes counts the notes named by a blocking problem, each once.
func (r *loadReport) problemNotes(declare string) int {
	n := len(r.bad) + len(r.dups) + len(r.noGrant) + len(r.clashes)
	if declare == "" {
		seen := map[string]bool{}
		for _, b := range r.broken {
			for _, x := range b.notes {
				seen[x] = true
			}
		}
		n += len(seen)
	}
	return n
}

// answer is the status block of a load that was kept, or of a dry run that
// would be.
func (r *loadReport) answer(ctx context.Context, s *session, l loadArgs, id int64) (answer.Answer, error) {
	tx := s.tx
	n := r.read
	st := &answer.Status{
		Did:     fmt.Sprintf("note load  %s from file %s", answer.Count(n, "note"), l.file),
		Changed: fmt.Sprintf("%s · %s, %s", answer.Count(n, "new note"), answer.Lines(r.lines), answer.Size(r.bytes)),
	}
	if l.into != "" {
		st.Did += " into " + l.into
	}
	if len(r.areas) == 1 {
		st.Where = "area " + r.areas[0] + " · custodian " + r.custodian
		if r.areas[0] == "(no area)" {
			st.Where = "no area · custodian " + r.custodian
		}
	} else {
		st.Where = "areas: " + r.areaLine()
	}
	st.Checked.Add("paths", fmt.Sprintf("%d new, none taken, none sent twice", n))
	st.Checked.Add("Grants", "write on every path")
	rulesLine := "none apply"
	switch {
	case len(r.broken) > 0:
		var ids []string
		for _, b := range r.broken {
			ids = append(ids, fmt.Sprintf("Rule %d on %s by %d notes", b.rule.ID, b.rule.On, len(b.notes)))
		}
		recorded := "recorded"
		if tx.DryRun {
			recorded = "would be recorded"
		}
		rulesLine = "broken on purpose, your reason " + recorded + " for the librarian: " + strings.Join(ids, ", ")
	case r.checked > 0:
		rulesLine = fmt.Sprintf("%d checks, all met", r.checked)
	}
	st.Checked.Add("Rules", rulesLine)
	if r.refs > 0 {
		st.Checked.Add("references", r.refsLine())
	}
	st.Checked.Add("sources", fmt.Sprintf("%d declared", r.sources))
	st.Checked.Add("folders", folderList(r.counts, r.folders))
	a := answer.Answer{Status: st}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = "dry run: nothing was filed. Below is exactly what this load would do without dry_run=true."
		if f := folderBody(r.counts, r.folders); f != "" {
			a.Body += "\n\n" + f
		}
		st.NoUndo = "a dry run changes nothing"
		a.Next = []answer.Call{l.call("request_id", againRequestID(tx))}
		return a, nil
	}
	a.Body = folderBody(r.counts, r.folders)
	undo := answer.C("note", "undo", "load", itoa(int(id)))
	st.Undo = &undo
	if len(r.folders) > 0 {
		top := l.into
		if top == "" {
			top = r.folders[0]
		}
		a.Next = append(a.Next, answer.LookAt(top))
	}
	return a, nil
}
