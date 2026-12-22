package library

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// setVisibility makes the workspace public (visibility=public
// confirm=<slug>) or private (visibility=private). Supabase holds the value
// the website and the human API check; the file keeps a copy, which the
// briefing and the overview warn from and which a visitor's read must also
// find public (workspace/read.go). Archived or deleting, the change is
// refused before it runs, as every change is.
func (l *lib) setVisibility(ctx context.Context, tx *workspace.Tx, a settingsArgs) (answer.Answer, error) {
	public := a.visibility == store.VisibilityPublic
	if public && humanOnly(tx) {
		if l.cfg.Settings != nil {
			cur, err := l.cfg.Settings.WorkspaceSettings(ctx, tx.WorkspaceID)
			if err != nil {
				return answer.Answer{}, err
			}
			if cur.Visibility == store.VisibilityPublic {
				return alreadyDone(tx, "already public", "the workspace is already public"), nil
			}
		}
		return leaveForHuman(ctx, tx, store.HumanOnlyVisibility, "make this workspace public", "the workspace's settings page, Visibility")
	}
	if r := mayChange(tx, ownRank, "visibility", true); r != nil {
		return answer.Answer{Refusal: r}, nil
	}
	if public && a.confirm == "" {
		return answer.Answer{}, errConfirm("visibility=public")
	}
	if l.cfg.Settings == nil {
		return answer.Answer{}, errNoSettings
	}
	cur, err := l.cfg.Settings.WorkspaceSettings(ctx, tx.WorkspaceID)
	if err != nil {
		return answer.Answer{}, err
	}
	if public && a.confirm != cur.Slug {
		fix := answer.C("library", "workspace", "visibility", "public", "confirm", cur.Slug)
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: "confirm= must be this workspace's slug, " + cur.Slug + ", typed back. Nothing was changed."}}, nil
	}
	kept, _, err := store.WorkspaceSetting(ctx, tx.Conn, store.SettingVisibility)
	if err != nil {
		return answer.Answer{}, err
	}
	if kept == "" {
		kept = store.VisibilityPrivate
	}
	count, err := store.CountContent(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	st := &answer.Status{Did: "library workspace  (made " + a.visibility + ")", Where: "the whole workspace"}
	if cur.Visibility == a.visibility && kept == a.visibility {
		st.Changed = "nothing: the workspace was already " + a.visibility
		st.NoUndo = "nothing changed"
	} else {
		if cur.Visibility != a.visibility && !tx.DryRun {
			if _, err := l.cfg.Settings.SetWorkspaceVisibility(ctx, tx.WorkspaceID, a.visibility, a.confirm); err != nil {
				return answer.Answer{}, err
			}
		}
		// The trail's "from" is the file's copy: when this write runs again
		// after Supabase already changed, it is still what the file had.
		if err := store.SetWorkspaceSetting(ctx, tx.Conn, store.SettingVisibility, a.visibility); err != nil {
			return answer.Answer{}, err
		}
		if err := recordStructure(ctx, tx, store.StructWorkspace, store.SettingVisibility, kept, a.visibility); err != nil {
			return answer.Answer{}, err
		}
		undo := answer.C("library", "workspace", "visibility", "private")
		st.Changed = fmt.Sprintf("the workspace is PUBLIC: anyone on the internet can read its %d notes, %d docs and %d tables on the website",
			count.Notes, count.Docs, count.Tables)
		st.Undo = &undo
		if !public {
			undo = answer.C("library", "workspace", "visibility", "public", "confirm", cur.Slug)
			st.Changed = "the workspace is private: only its members can read it; a visitor already reading is cut off within a minute"
			if humanOnly(tx) {
				st.Undo, st.NoUndo = nil, "only the human makes the workspace public again, on the website's settings page"
			}
		}
	}
	st.Checked = visibilityChecks(public, count)
	if public {
		if err := closeForHuman(ctx, tx, store.HumanOnlyVisibility, "Done by the human on the website: the workspace was made public.", &st.Checked); err != nil {
			return answer.Answer{}, err
		}
	}
	l.forget(tx)
	return settingsAnswer(tx, st, answer.C("library", "workspace")), nil
}

// visibilityChecks says what a visitor reads and what stays hidden.
func visibilityChecks(public bool, count store.ContentCount) answer.Checks {
	var checks answer.Checks
	if !public {
		checks.Add("visitors", "none: the website answers as if the workspace did not exist")
		return checks
	}
	checks.Add("readable by anyone", fmt.Sprintf("%d notes with their history, %d docs with downloads, %d tables with their rows and history, the Conventions, the folder tree, the workspace's name, description and organization",
		count.Notes, count.Docs, count.Tables))
	checks.Add("authors", "bots by name and rank; humans only as \"human\"")
	checks.Add("stays hidden", "the desk, comments, the trail and activity, Grants, groups and Rules, the settings history, plan and billing, retained copies and the whole-file download")
	checks.Add("bots and changes", "unchanged: bots still need a PAT, and visitors change nothing")
	checks.Add("when it stops", "visibility=private; every visitor is cut off within a minute")
	return checks
}
