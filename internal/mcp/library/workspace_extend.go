package library

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/demo"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// DemoExtender extends a live demo once: supabase.Client. extended is
// false when it had been extended already.
type DemoExtender interface {
	ExtendDemo(ctx context.Context, workspaceID string) (endsAt time.Time, extended bool, err error)
}

// extendDemo is library op=workspace extend=true: the Chief of Staff gives
// a demo workspace its one extension of 15 minutes (ARCHITECTURE.md section
// 9, "Demo workspaces"). Supabase keeps the time. The file records that the
// extension was made, so this write running again on a fresh copy after
// Supabase already extended is told apart from a second extension.
func (l *lib) extendDemo(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
	if r := mayChange(tx, ownRank, "demo time", true); r != nil {
		return answer.Answer{Refusal: r}, nil
	}
	s, ok := demo.From(ctx)
	if !ok {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict,
			Why: "This is not a demo workspace, so it has no time to extend. Nothing was changed."}}, nil
	}
	if l.cfg.Demos == nil {
		return answer.Answer{}, errNoSettings
	}
	kept, _, err := store.WorkspaceSetting(ctx, tx.Conn, store.SettingDemoExtended)
	if err != nil {
		return answer.Answer{}, err
	}
	if s.Extended() && kept != "" {
		return answer.Answer{Refusal: alreadyExtended(s.DeletesAt())}, nil
	}
	st := &answer.Status{Did: "library workspace  (demo extended)", Where: "the whole workspace"}
	ends := s.DeletesAt().Add(demo.Extension)
	if !tx.DryRun {
		var extended bool
		ends, extended, err = l.cfg.Demos.ExtendDemo(ctx, tx.WorkspaceID)
		if err != nil {
			return answer.Answer{}, err
		}
		if !extended && kept != "" {
			return answer.Answer{Refusal: alreadyExtended(ends)}, nil
		}
	}
	if err := store.SetWorkspaceSetting(ctx, tx.Conn, store.SettingDemoExtended, store.FormatTime(tx.Now)); err != nil {
		return answer.Answer{}, err
	}
	if err := recordStructure(ctx, tx, store.StructWorkspace, "demo", "deleted at "+demo.Stamp(s.DeletesAt()), "deleted at "+demo.Stamp(ends)); err != nil {
		return answer.Answer{}, err
	}
	st.Changed = "the demo now ends at " + demo.Stamp(ends) + ", 15 minutes later; everything in it is deleted then"
	st.NoUndo = "a demo is extended once and never shortened"
	var checks answer.Checks
	checks.Add("extensions left", "none: this was the one")
	st.Checked = checks
	l.forget(tx)
	return settingsAnswer(tx, st, answer.C("library", "workspace")), nil
}

func alreadyExtended(ends time.Time) *answer.Refusal {
	return &answer.Refusal{Code: obs.Conflict,
		Why: "This demo was extended once already, the most it can be; it ends at " + demo.Stamp(ends) + ". Nothing was changed."}
}
