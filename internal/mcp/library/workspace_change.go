package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// changeSettings changes the name, slug and description. Supabase holds
// them; the change is made there inside the workspace write, so a refusal
// there refuses the call, and the trail row is written in the same
// transaction as the file's copy of the new values.
func (l *lib) changeSettings(ctx context.Context, tx *workspace.Tx, a settingsArgs) (answer.Answer, error) {
	if a.slug != nil {
		if r := mayChange(tx, ownRank, "slug", true); r != nil {
			return answer.Answer{Refusal: r}, nil
		}
	}
	if a.name != nil || a.description != nil {
		what := "name"
		if a.name == nil {
			what = "description"
		}
		if r := mayChange(tx, nameRank, what, false); r != nil {
			return answer.Answer{Refusal: r}, nil
		}
	}
	if l.cfg.Settings == nil {
		return answer.Answer{}, errNoSettings
	}
	cur, err := l.cfg.Settings.WorkspaceSettings(ctx, tx.WorkspaceID)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	if a.slug != nil {
		status, err := l.cfg.Settings.WorkspaceSlugStatus(ctx, tx.WorkspaceID, *a.slug)
		if err != nil {
			return answer.Answer{}, err
		}
		if r := slugRefusal(status, *a.slug, cur.OrganizationSlug); r != nil {
			return answer.Answer{Refusal: r}, nil
		}
		checks.Add("slug "+*a.slug, map[bool]string{true: "already this workspace's", false: "free in organization " + cur.OrganizationSlug}[status == supabase.SlugSame])
	}

	after := map[string]string{store.SettingName: cur.Name, store.SettingSlug: cur.Slug, store.SettingDescription: cur.Description}
	before := map[string]string{store.SettingName: cur.Name, store.SettingSlug: cur.Slug, store.SettingDescription: cur.Description}
	for field, v := range map[string]*string{store.SettingName: a.name, store.SettingSlug: a.slug, store.SettingDescription: a.description} {
		if v != nil {
			after[field] = *v
		}
	}
	differs := after[store.SettingName] != cur.Name || after[store.SettingSlug] != cur.Slug || after[store.SettingDescription] != cur.Description
	if differs && !tx.DryRun {
		d, err := l.cfg.Settings.ChangeWorkspaceSettings(ctx, tx.WorkspaceID, supabase.SettingsChange{Name: a.name, Slug: a.slug, Description: a.description})
		if obs.CodeOf(err) == obs.Conflict && a.slug != nil {
			// Taken between the check and the change.
			return answer.Answer{Refusal: slugRefusal(supabase.SlugTaken, *a.slug, cur.OrganizationSlug)}, nil
		}
		if err != nil {
			return answer.Answer{}, err
		}
		after = map[string]string{store.SettingName: d.NameAfter, store.SettingSlug: d.SlugAfter, store.SettingDescription: d.DescriptionAfter}
	}

	var changed []string
	for _, field := range []string{store.SettingName, store.SettingSlug, store.SettingDescription} {
		from, to := before[field], after[field]
		if from == to {
			// This write may be running again after Supabase already
			// changed: the file's copy still has the value from before.
			if kept, ok, err := store.WorkspaceSetting(ctx, tx.Conn, field); err != nil {
				return answer.Answer{}, err
			} else if ok && kept != to {
				from = kept
			}
		}
		if err := store.SetWorkspaceSetting(ctx, tx.Conn, field, to); err != nil {
			return answer.Answer{}, err
		}
		if from == to {
			continue
		}
		if err := recordStructure(ctx, tx, store.StructWorkspace, field, from, to); err != nil {
			return answer.Answer{}, err
		}
		changed = append(changed, fmt.Sprintf("%s: %s → %s", field, quoteOrNone(from), quoteOrNone(to)))
		before[field] = from
	}

	st := &answer.Status{Did: "library workspace  " + after[store.SettingName] + "  (settings changed)", Where: "organization " + cur.OrganizationSlug}
	if len(changed) == 0 {
		st.Changed = "nothing: the settings already were as asked"
	} else {
		st.Changed = strings.Join(changed, " · ")
	}
	if before[store.SettingSlug] != after[store.SettingSlug] {
		checks.Add("old address "+cur.OrganizationSlug+"/"+before[store.SettingSlug], "stops working now; nothing redirects it")
	}
	checks.Add("bots' PATs and connections", "unchanged: they name the workspace by id, not slug")
	st.Checked = checks
	if len(changed) > 0 {
		var undo []string
		if a.name != nil && before[store.SettingName] != after[store.SettingName] {
			undo = append(undo, "name", before[store.SettingName])
		}
		if a.slug != nil && before[store.SettingSlug] != after[store.SettingSlug] {
			undo = append(undo, "slug", before[store.SettingSlug])
		}
		if a.description != nil && before[store.SettingDescription] != after[store.SettingDescription] {
			undo = append(undo, "description", before[store.SettingDescription])
		}
		u := answer.C("library", "workspace", undo...)
		st.Undo = &u
	} else {
		st.NoUndo = "nothing changed"
	}
	return settingsAnswer(tx, st, answer.C("library", "workspace")), nil
}

// slugRefusal is the refusal for a slug the workspace cannot take, nil
// when it can.
func slugRefusal(status, slug, org string) *answer.Refusal {
	switch status {
	case supabase.SlugFree, supabase.SlugSame:
		return nil
	case supabase.SlugTaken:
		return &answer.Refusal{Code: obs.Conflict, Why: "Another workspace of organization " + org + " has the slug " + slug + ". Nothing was changed. Choose another slug=."}
	case supabase.SlugReserved:
		return &answer.Refusal{Code: obs.BadRequest, Why: "The slug " + slug + " is kept for Veratheon's own addresses. Nothing was changed. Choose another slug=."}
	}
	return &answer.Refusal{Code: obs.BadRequest, Why: "A slug is 3 to 40 lower case letters, digits and single hyphens. Nothing was changed."}
}

// settingsAnswer is the answer to a settings change. It is not marked as an
// override: these settings are the Chief of Staff's own to change.
func settingsAnswer(tx *workspace.Tx, st *answer.Status, next ...answer.Call) answer.Answer {
	a := answer.Answer{Status: st, Next: next}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = dryRunLead
	}
	return a
}

func quoteOrNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return fmt.Sprintf("%q", s)
}
