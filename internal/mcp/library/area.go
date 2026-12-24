package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/itempath"
	"github.com/rafritts/veratheon/internal/mcp/locate"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/rules"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

var areaOp = verb.Op{
	Name:    "area",
	Summary: "Create an area (name and purpose; folder and prefix default from the name), describe it (name alone), or archive it (archive=true; archive=false brings it back).",
	Args: []verb.Arg{
		{Name: "name", Type: verb.String, Required: true, Summary: "Its name: finance-reports. 1 to 40 lower case letters, digits and hyphens.", Mend: verb.MendName('-', 40)},
		{Name: "purpose", Type: verb.String, Summary: "One sentence: what belongs here, one line of at most 300 bytes. Given for a new name, creates it."},
		{Name: "folder", Type: verb.String, Summary: "Default <name>/."},
		{Name: "prefix", Type: verb.String, Summary: "Table prefix: lower case letters, digits and _, such as fin_. Default <name>_. A table belongs to the area whose prefix starts its name."},
		{Name: "archive", Type: verb.Boolean, Summary: "true archives it (nothing moves); false brings it back."},
	},
	Mutates: true,
	Build:   buildArea,
}

type areaArgs struct {
	name, purpose, folder, prefix string
	archive, archiveSent          bool
}

func buildArea(args verb.Args) (verb.Work, error) {
	var a areaArgs
	n, err := args.Need("name")
	if err != nil {
		return verb.Work{}, err
	}
	if a.name, err = cleanName("name", n); err != nil {
		return verb.Work{}, err
	}
	p, err := args.String("purpose")
	if err != nil {
		return verb.Work{}, err
	}
	if a.purpose, err = oneLine("purpose", p); err != nil {
		return verb.Work{}, err
	}
	f, err := args.String("folder")
	if err != nil {
		return verb.Work{}, err
	}
	if a.folder = a.name + "/"; strings.TrimSpace(f) != "" {
		if a.folder, err = itempath.CleanFolder("folder", f); err != nil {
			return verb.Work{}, err
		}
	}
	px, err := args.String("prefix")
	if err != nil {
		return verb.Work{}, err
	}
	if a.prefix = strings.ReplaceAll(a.name, "-", "_") + "_"; strings.TrimSpace(px) != "" {
		a.prefix = strings.TrimSpace(px)
		for _, r := range a.prefix {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
				return verb.Work{}, obs.E(obs.BadRequest, "argument prefix must be lower case letters, digits and _, such as fin_", nil)
			}
		}
	}
	a.archiveSent = args.Has("archive")
	if a.archive, err = args.Bool("archive"); err != nil {
		return verb.Work{}, err
	}
	if a.archiveSent && a.purpose != "" {
		return verb.Work{}, obs.E(obs.BadRequest, "argument archive cannot be sent with purpose", nil)
	}
	return verb.Work{Target: a.folder, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		existing, err := store.AreaByName(ctx, tx.Conn, a.name)
		exists := err == nil
		if err != nil && obs.CodeOf(err) != obs.NotFound {
			return answer.Answer{}, err
		}
		switch {
		case a.archiveSent && !exists, !a.archiveSent && a.purpose == "" && !exists:
			fix := answer.C("library", "area", "name", a.name, "purpose", "…")
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Why: "There is no area named " + a.name + ".", Fix: &fix},
				Next: []answer.Call{answer.C("look", "")}}, nil
		case a.archiveSent:
			return archiveArea(ctx, tx, existing, a.archive)
		case a.purpose != "" && exists:
			fix := answer.C("library", "area", "name", a.name)
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Why: "An area named " + a.name + " already exists.", Fix: &fix}}, nil
		case a.purpose != "":
			return createArea(ctx, tx, a)
		}
		return describeArea(ctx, tx, existing)
	}}, nil
}

// reserved are folders no area may take or contain.
var reserved = []string{"library/"}

func createArea(ctx context.Context, tx *workspace.Tx, a areaArgs) (answer.Answer, error) {
	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	for _, r := range reserved {
		if strings.HasPrefix(a.folder, r) || strings.HasPrefix(r, a.folder) {
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest,
				Why: "An area cannot be made at or around " + r + ", which Veratheon keeps for its own purpose."}}, nil
		}
	}
	for _, x := range areas {
		clash := ""
		switch {
		case x.Folder == a.folder:
			clash = "its folder " + a.folder + " is already area " + x.Name + "'s"
		case strings.HasPrefix(a.folder, x.Folder) || strings.HasPrefix(x.Folder, a.folder):
			clash = "its folder " + a.folder + " would sit inside or around area " + x.Name + "'s folder " + x.Folder
		case x.TablePrefix != "" && (strings.HasPrefix(a.prefix, x.TablePrefix) || strings.HasPrefix(x.TablePrefix, a.prefix)):
			clash = "its table prefix " + a.prefix + " overlaps area " + x.Name + "'s prefix " + x.TablePrefix
		}
		if clash != "" {
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Why: "This area cannot be made: " + clash + ". Choose another folder= or prefix=."}}, nil
		}
	}
	_, already, err := store.NotesUnder(ctx, tx.Conn, a.folder, 0)
	if err != nil {
		return answer.Answer{}, err
	}
	if err := store.InsertArea(ctx, tx.Conn, store.Area{Name: a.name, Purpose: a.purpose, Folder: a.folder,
		TablePrefix: a.prefix, CreatedBy: tx.Caller.ID, CreatedAt: tx.Now}); err != nil {
		return answer.Answer{}, err
	}
	if err := recordStructure(ctx, tx, store.StructArea, "area "+a.name, "",
		fmt.Sprintf("folder %s, tables %s…: %s", a.folder, a.prefix, a.purpose)); err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("folder "+a.folder, fmt.Sprintf("free, %d notes already there", already))
	checks.Add("prefix "+a.prefix, "free")
	pl, err := locate.Path(ctx, tx, a.folder)
	if err != nil {
		return answer.Answer{}, err
	}
	undo := answer.C("library", "area", "name", a.name, "archive", "true")
	st := &answer.Status{
		Did:     "library area  " + a.name + "  (created)",
		Where:   pl.String(),
		Changed: fmt.Sprintf("area %s: folder %s, tables %s…, purpose %q", a.name, a.folder, a.prefix, a.purpose),
		Checked: checks,
		Undo:    &undo,
	}
	return finish(tx, st, "",
		answer.C("library", "view", "on", "area:"+a.name),
		answer.C("look", "", "at", a.folder)), nil
}

func archiveArea(ctx context.Context, tx *workspace.Tx, a store.Area, archive bool) (answer.Answer, error) {
	if store.BuiltinArea(a.Name) {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest,
			Why: "Area " + a.Name + " is built in and cannot be archived."}}, nil
	}
	word, undoVal := "archived", "false"
	if !archive {
		word, undoVal = "brought back", "true"
	}
	changed := "nothing: the area was already " + word
	if a.Archived != archive {
		if err := store.SetAreaArchived(ctx, tx.Conn, a.Name, archive); err != nil {
			return answer.Answer{}, err
		}
		state := map[bool]string{true: "archived", false: "in use"}
		if err := recordStructure(ctx, tx, store.StructArea, "area "+a.Name, state[a.Archived], state[archive]); err != nil {
			return answer.Answer{}, err
		}
		changed = fmt.Sprintf("area %s %s", a.Name, word)
	}
	var checks answer.Checks
	checks.Add("notes and tables", "not moved or removed")
	undo := answer.C("library", "area", "name", a.Name, "archive", undoVal)
	st := &answer.Status{Did: "library area  " + a.Name + "  (" + word + ")", Where: "area " + a.Name, Changed: changed, Checked: checks, Undo: &undo}
	return finish(tx, st, "", answer.C("look", "")), nil
}

func describeArea(ctx context.Context, tx *workspace.Tx, a store.Area) (answer.Answer, error) {
	_, notes, err := store.NotesUnder(ctx, tx.Conn, a.Folder, 0)
	if err != nil {
		return answer.Answer{}, err
	}
	tables, err := areaTables(ctx, tx, a)
	if err != nil {
		return answer.Answer{}, err
	}
	allRules, err := rules.InForce(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	var ruleLines []string
	for _, r := range allRules {
		if ruleInArea(r, a) {
			ruleLines = append(ruleLines, fmt.Sprintf("Rule %d (%s: %s)", r.ID, r.Kind, r.Requires()))
		}
	}
	var b strings.Builder
	state := ""
	if a.Archived {
		state = " (archived)"
	}
	prefix := orNone(a.TablePrefix)
	if a.TablePrefix != "" {
		prefix = a.TablePrefix + "…"
	}
	fmt.Fprintf(&b, "library: area %s%s\n  purpose: %s\n  folder: %s · %d notes · tables: %s (%d)",
		a.Name, state, a.Purpose, a.Folder, notes, prefix, len(tables))
	if len(tables) > 0 {
		fmt.Fprintf(&b, "\n  tables (%d): %s", len(tables), capList(tables))
	}
	fmt.Fprintf(&b, "\n  Rules (%d): %s", len(ruleLines), orNone(capList(ruleLines)))
	return answer.Answer{Body: b.String(), Next: []answer.Call{
		answer.C("library", "view", "on", "area:"+a.Name), answer.C("look", "", "at", a.Folder)}}, nil
}

// areaTables returns the workspace tables whose names start with a's prefix.
func areaTables(ctx context.Context, tx *workspace.Tx, a store.Area) ([]string, error) {
	if a.TablePrefix == "" {
		return nil, nil
	}
	all, err := store.BotTables(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, name := range all {
		if strings.HasPrefix(name, a.TablePrefix) {
			out = append(out, name)
		}
	}
	return out, nil
}

// ruleInArea reports whether r is attached to a, a folder inside a, or a table
// under a's prefix.
func ruleInArea(r rules.Rule, a store.Area) bool {
	switch r.On.Kind {
	case rules.OnArea:
		return r.On.Name == a.Name
	case rules.OnFolder:
		return strings.HasPrefix(r.On.Name, a.Folder)
	case rules.OnTable:
		return a.TablePrefix != "" && strings.HasPrefix(r.On.Name, a.TablePrefix)
	}
	return false
}
