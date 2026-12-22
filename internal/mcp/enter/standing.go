package enter

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// standing is the workspace's own state, first in the briefing so no bot
// starts work without knowing: public, deletion requested, or archived. Both come
// from the file: the archived mark is what refuses changes, and the
// deletion time is the file's copy of Supabase's, written by the op that
// requested it.
func standing(ctx context.Context, conn *sql.Conn, line func(string, ...any)) error {
	if public, err := store.Public(ctx, conn); err != nil {
		return err
	} else if public {
		line("PUBLIC: anything filed here can be read by anyone on the internet, on the website: notes, docs, tables and Conventions.")
		line("File nothing here that is not for everyone. A Chief of Staff makes it private with library op=workspace visibility=private; the human can on its settings page.\n")
	}
	deletion, _, err := store.WorkspaceSetting(ctx, conn, store.SettingDeletion)
	if err != nil {
		return err
	}
	if deletion != "" {
		line("DELETION REQUESTED at %s: this workspace is not served and is deleted for good 30 days after that.", deletion)
		line("Only its settings, this briefing and watch op=overview are served. A Chief of Staff can keep it with library op=workspace delete=false; the human can on its settings page.\n")
	}
	a, ok, err := store.Archived(ctx, conn)
	if err != nil || !ok {
		return err
	}
	by := a.ByName
	if by == "" {
		by = "someone no longer here"
	}
	line("ARCHIVED at %s by %s: everything here can be read, and every change by anyone is refused.", store.FormatTime(a.At), by)
	line("Do not start work that writes. A Chief of Staff brings it back with library op=workspace archive=false; the human can on its settings page.\n")
	return nil
}
