package library

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// ParseItemsKept checks an items_kept value: forever, or a number of days
// written Nd within limits. It returns the value as stored.
func ParseItemsKept(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == store.ItemsKeptForever {
		return s, nil
	}
	n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
	if err != nil || !strings.HasSuffix(s, "d") || n < limits.ItemsKeptDaysMin || n > limits.ItemsKeptDaysMax {
		return "", obs.Ef(obs.BadRequest, nil, "argument items_kept must be forever or a number of days from %d to %d written like 90d", limits.ItemsKeptDaysMin, limits.ItemsKeptDaysMax)
	}
	return strconv.Itoa(n) + "d", nil
}

// setItemsKept changes how long finished work-queue items are kept. It is
// the file's setting alone, so it needs no settings store. The librarian,
// the Chief of Staff and the human change it; support may not, since it
// decides what the owner keeps.
func setItemsKept(ctx context.Context, tx *workspace.Tx, value string) (answer.Answer, error) {
	if r := mayChange(tx, nameRank, "items_kept", true); r != nil {
		return answer.Answer{Refusal: r}, nil
	}
	was, err := store.ItemsKept(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	st := &answer.Status{Did: "library workspace  items_kept=" + value, Where: "the whole workspace"}
	if was == value {
		tx.Unchanged()
		st.Changed = "nothing: items_kept is already " + value
		st.NoUndo = "nothing changed"
	} else {
		if err := store.SetWorkspaceSetting(ctx, tx.Conn, store.SettingItemsKept, value); err != nil {
			return answer.Answer{}, err
		}
		if err := recordStructure(ctx, tx, store.StructWorkspace, store.SettingItemsKept, was, value); err != nil {
			return answer.Answer{}, err
		}
		st.Changed = fmt.Sprintf("items_kept %s (was %s)", value, was)
		undo := answer.C("library", "workspace", "items_kept", was)
		st.Undo = &undo
	}
	var checks answer.Checks
	checks.Add("issues", "never pruned, whatever items_kept says")
	checks.Add("queue items", "done and dropped ones are kept for "+keptWords(value)+"; stuck ones are never pruned")
	st.Checked = checks
	return settingsAnswer(tx, st, answer.C("library", "workspace")), nil
}

func keptWords(v string) string {
	if v == store.ItemsKeptForever {
		return "ever"
	}
	return strings.TrimSuffix(v, "d") + " days"
}
