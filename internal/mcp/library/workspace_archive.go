package library

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// setArchived archives the workspace or brings it back. The mark is the
// file's (store.SetArchived): every later write reads it in its own
// transaction and is refused (workspace.archivedRefusal). Supabase keeps a
// copy so the web app can show it; it is set in the same call, so a
// failure there refuses the change.
func (l *lib) setArchived(ctx context.Context, tx *workspace.Tx, archive bool) (answer.Answer, error) {
	if r := mayChange(tx, ownRank, "archived state", true); r != nil {
		return answer.Answer{Refusal: r}, nil
	}
	if l.cfg.Settings == nil {
		return answer.Answer{}, errNoSettings
	}
	_, was, err := store.Archived(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	word, undoVal := "archived", "false"
	if !archive {
		word, undoVal = "brought back", "true"
	}
	st := &answer.Status{Did: "library workspace  (" + word + ")", Where: "the whole workspace"}
	var checks answer.Checks
	switch {
	case was == archive:
		// Only bringing back reaches here unchanged: archiving an archived
		// workspace is refused before the op runs, as any change is.
		st.Changed = "nothing: it was not archived"
		st.NoUndo = "nothing changed"
	default:
		if !tx.DryRun {
			if _, err := l.cfg.Settings.SetWorkspaceArchived(ctx, tx.WorkspaceID, archive); err != nil {
				return answer.Answer{}, err
			}
		}
		at := time.Time{}
		if archive {
			at = tx.Now
		}
		if err := store.SetArchived(ctx, tx.Conn, at, tx.Caller.ID); err != nil {
			return answer.Answer{}, err
		}
		state := map[bool]string{true: "archived", false: "in use"}
		if err := recordStructure(ctx, tx, store.StructWorkspace, "archived", state[was], state[archive]); err != nil {
			return answer.Answer{}, err
		}
		undo := answer.C("library", "workspace", "archive", undoVal)
		st.Undo = &undo
		if archive {
			st.Changed = "the workspace is archived: every change by anyone is refused until it is brought back"
		} else {
			st.Changed = "the workspace is in use again: changes are accepted as before"
		}
	}
	if archive {
		checks.Add("reads, downloads and the read trail", "keep working")
		checks.Add("one-time codes", "cannot be made or redeemed while archived; PATs already issued keep working, for reads")
		checks.Add("who brings it back", "a Chief of Staff (library op=workspace archive=false) or the human, on the settings page")
	} else {
		checks.Add("everything in it", "as it was when archived")
	}
	st.Checked = checks
	return settingsAnswer(tx, st, answer.C("library", "workspace")), nil
}
