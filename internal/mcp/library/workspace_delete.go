package library

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/plans"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// setDeletion requests the workspace's deletion (delete=true confirm=<slug>)
// or cancels it (delete=false). Supabase decides: the slug typed back, the
// 30-day grace period. Both work while the workspace is archived, and while
// deletion is requested, when nothing else does. The file keeps when
// deletion was requested, so the trail row is right if this write runs
// again after Supabase already changed.
func (l *lib) setDeletion(ctx context.Context, tx *workspace.Tx, a settingsArgs) (answer.Answer, error) {
	what := "deletion"
	if a.del && humanOnly(tx) {
		if l.cfg.Settings != nil {
			cur, err := l.cfg.Settings.WorkspaceSettings(ctx, tx.WorkspaceID)
			if err != nil {
				return answer.Answer{}, err
			}
			if cur.Status == supabase.StatusDeleting {
				return alreadyDone(tx, "deletion already requested", "the human has already asked for this workspace's deletion"), nil
			}
		}
		// Works while archived, as the human's deletion does: the request is
		// resolved by the human asking for the deletion, which works while
		// archived too, or declined once the workspace is brought back.
		return leaveForHuman(ctx, tx, store.HumanOnlyDeletion, "ask for this workspace to be deleted", "the workspace's settings page, Delete")
	}
	if r := mayChange(tx, ownRank, what, true); r != nil {
		return answer.Answer{Refusal: r}, nil
	}
	if a.del && a.confirm == "" {
		return answer.Answer{}, errConfirm("delete=true")
	}
	if l.cfg.Settings == nil {
		return answer.Answer{}, errNoSettings
	}
	cur, err := l.cfg.Settings.WorkspaceSettings(ctx, tx.WorkspaceID)
	if err != nil {
		return answer.Answer{}, err
	}
	kept, _, err := store.WorkspaceSetting(ctx, tx.Conn, store.SettingDeletion)
	if err != nil {
		return answer.Answer{}, err
	}
	deleting := cur.Status == supabase.StatusDeleting && cur.DeleteRequestedAt != nil
	if a.del {
		return l.requestDeletion(ctx, tx, a, cur, deleting, kept)
	}
	return l.cancelDeletion(ctx, tx, cur, deleting, kept)
}

func (l *lib) requestDeletion(ctx context.Context, tx *workspace.Tx, a settingsArgs, cur supabase.Settings, deleting bool, kept string) (answer.Answer, error) {
	if a.confirm != cur.Slug {
		fix := answer.C("library", "workspace", "delete", "true", "confirm", cur.Slug)
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: "confirm= must be this workspace's slug, " + cur.Slug + ", typed back. Nothing was changed."}}, nil
	}
	st := &answer.Status{Did: "library workspace  (deletion requested)", Where: "the whole workspace"}
	requested := tx.Now
	if deleting {
		requested = *cur.DeleteRequestedAt
	} else if !tx.DryRun {
		at, err := l.cfg.Settings.RequestWorkspaceDeletion(ctx, tx.WorkspaceID, a.confirm)
		if err != nil {
			return answer.Answer{}, err
		}
		requested = at
	}
	deletes := requested.Add(plans.DeletionGrace)
	now := store.FormatTime(requested)
	if err := store.SetWorkspaceSetting(ctx, tx.Conn, store.SettingDeletion, now); err != nil {
		return answer.Answer{}, err
	}
	if deleting && kept != "" {
		st.Changed = "nothing: deletion was requested at " + stamp(requested) + "; it takes effect at " + stamp(deletes)
	} else {
		if err := recordStructure(ctx, tx, store.StructWorkspace, "deletion", "not requested", "requested; deleted for good at "+stamp(deletes)); err != nil {
			return answer.Answer{}, err
		}
		st.Changed = "deletion requested: the workspace is deleted for good at " + stamp(deletes)
	}
	undo := answer.C("library", "workspace", "delete", "false")
	st.Undo = &undo
	var checks answer.Checks
	checks.Add("from now", "the workspace is not served: every call by anyone is refused except reading its settings, enter op=briefing, watch op=overview and cancelling the deletion")
	checks.Add("the human's download", "keeps working until "+stamp(deletes))
	checks.Add("cancelling", "a Chief of Staff (library op=workspace delete=false) or the human, until "+stamp(deletes))
	note := "Done by the human on the website: deletion was requested; the workspace is deleted for good at " + stamp(deletes) + " unless it is cancelled."
	if err := closeForHuman(ctx, tx, store.HumanOnlyDeletion, note, &checks); err != nil {
		return answer.Answer{}, err
	}
	st.Checked = checks
	l.forget(tx)
	return settingsAnswer(tx, st, undo), nil
}

func (l *lib) cancelDeletion(ctx context.Context, tx *workspace.Tx, cur supabase.Settings, deleting bool, kept string) (answer.Answer, error) {
	if !deleting && kept == "" {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Why: "No deletion of this workspace has been requested. Nothing was changed."}}, nil
	}
	if deleting && !tx.DryRun {
		if _, err := l.cfg.Settings.CancelWorkspaceDeletion(ctx, tx.WorkspaceID); err != nil {
			if obs.CodeOf(err) == obs.Conflict {
				return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict,
					Why: "The 30 days in which this deletion could be cancelled are over. Nothing was changed."}}, nil
			}
			return answer.Answer{}, err
		}
	}
	// !deleting with a kept time: this write is running again after
	// Supabase already cancelled it.
	from := kept
	if from == "" && cur.DeleteRequestedAt != nil {
		from = store.FormatTime(*cur.DeleteRequestedAt)
	}
	if err := store.SetWorkspaceSetting(ctx, tx.Conn, store.SettingDeletion, ""); err != nil {
		return answer.Answer{}, err
	}
	if err := recordStructure(ctx, tx, store.StructWorkspace, "deletion", "requested at "+from, "cancelled"); err != nil {
		return answer.Answer{}, err
	}
	st := &answer.Status{Did: "library workspace  (deletion cancelled)", Where: "the whole workspace",
		Changed: "the deletion is cancelled: the workspace is served again"}
	var checks answer.Checks
	if a, ok, err := store.Archived(ctx, tx.Conn); err != nil {
		return answer.Answer{}, err
	} else if ok {
		checks.Add("archived", "still, since "+stamp(a.At)+": it can be read, not changed")
	} else {
		checks.Add("archived", "no")
	}
	st.Checked = checks
	st.NoUndo = "ask again with delete=true confirm=" + cur.Slug + "; the 30 days start over"
	if humanOnly(tx) {
		st.NoUndo = "only the human asks for deletion again, on the website's settings page; the 30 days start over"
	}
	l.forget(tx)
	return settingsAnswer(tx, st, answer.C("library", "workspace")), nil
}

// forget drops this machine's cached account state, so the next call
// meets the new state rather than one up to five minutes old. Other
// machines meet it when their cache next refreshes.
func (l *lib) forget(tx *workspace.Tx) {
	if l.cfg.Forget != nil && !tx.DryRun {
		l.cfg.Forget(tx.WorkspaceID)
	}
}
