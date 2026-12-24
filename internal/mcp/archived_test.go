package mcp

import (
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/doc"
	"github.com/rafritts/veratheon/internal/mcp/library"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/workspace"
)

// Every op that changes the workspace, or hands out the means to (an
// upload address), is refused while it is archived: each verb's own
// example, run as the human and as tyrant, so the only refusal left is
// the archive. The few that must work then say so with WhileArchived,
// and are listed here.
func TestEveryWritePathIsRefusedWhileArchived(t *testing.T) {
	w := verbtest.New(t)
	sb := verbtest.NewSettings(w.Clock.Now)
	tyrant := w.Tyrant()
	human := w.Human()
	verbs := Verbs(verbtest.ConfirmKey, library.Config{Settings: sb}, doc.Config{})
	lib := verbNamed(t, verbs, "library")
	verbtest.Want(t, w.Do(w.A, tyrant, lib, "workspace", verb.Args{"archive": true}), obs.OK)

	mayPass := map[string]bool{"library workspace": true}
	tried := 0
	for _, v := range verbs {
		for _, o := range v.Ops {
			if o.Build == nil {
				continue
			}
			args := argsOf(t, o, verb.Example(v, o).Arguments())
			work, err := o.Build(args)
			if err != nil {
				continue // TestEveryExampleIsAValidCall reports it
			}
			if !(o.Mutates || work.Mutates || work.Outside) {
				continue
			}
			if work.WhileArchived {
				if !mayPass[v.Name+" "+o.Name] {
					t.Errorf("%s op=%s passes an archived workspace", v.Name, o.Name)
				}
				continue
			}
			for _, cred := range []workspace.Credential{human, tyrant} {
				a := w.Do(w.A, cred, v, o.Name, args)
				if a.Code() != obs.WorkspaceArchived {
					t.Errorf("%s op=%s %v while archived: %s", v.Name, o.Name, args, a.Render())
				}
			}
			tried++
		}
	}
	// Changes the examples do not show: SQL that writes, and each setting.
	for _, c := range []struct {
		verb, op string
		args     verb.Args
	}{
		{"record", "sql", verb.Args{"sql": "CREATE TABLE notes_x (id INTEGER PRIMARY KEY)"}},
		{"library", "workspace", verb.Args{"name": "Money"}},
		{"library", "workspace", verb.Args{"slug": "money"}},
		{"library", "workspace", verb.Args{"description": "x"}},
	} {
		a := w.Do(w.A, tyrant, verbNamed(t, verbs, c.verb), c.op, c.args)
		verbtest.Want(t, a, obs.WorkspaceArchived)
		tried++
	}
	if tried < 20 {
		t.Fatalf("only %d write paths were tried; the example walk is broken", tried)
	}
	t.Logf("%d write paths refused while archived", tried)
	if sb.S.Name != "Finance" {
		t.Fatal("a refused change reached settings store")
	}
	// Reads go on.
	verbtest.Want(t, w.Do(w.A, tyrant, lib, "workspace", verb.Args{}), obs.OK)
	verbtest.Want(t, w.Do(w.A, tyrant, verbNamed(t, verbs, "look"), "", verb.Args{}), obs.OK)
}

func verbNamed(t *testing.T, vs []verb.Verb, name string) verb.Verb {
	t.Helper()
	for _, v := range vs {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("no verb %s", name)
	return verb.Verb{}
}
