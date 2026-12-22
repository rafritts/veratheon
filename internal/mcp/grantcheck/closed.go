package grantcheck

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A view must be faithful: a folder the caller may not read is closed, not
// empty, and says so with the call that asks for it. Every view of a
// folder (look, note op=list, doc op=list, record op=tables area=) uses
// Closed, so none of them reads as "nothing here" when it means "nothing
// here for you".

// Closed is what a view of folder says about what the caller cannot see:
// the sentence, and the desk call that asks for read when the folder
// itself is closed. shown is how many things the view did list, hidden how
// many under folder it left out. ok is false when there is nothing to say:
// the caller reads the folder and nothing was left out.
//
// words, when given, says what hidden is made of ("1 note, 2 tables").
// Bots' own folders (home/, guests/) are never asked for: what is closed
// there belongs to another bot, so only the count is said.
//
// For an area's own folder the call asks for read on the area, which
// reaches its tables too.
func Closed(ctx context.Context, tx *workspace.Tx, folder string, shown, hidden int, words string) (line string, ask *answer.Call, ok bool) {
	if words == "" {
		words = answer.Count(hidden, "thing")
	}
	own := under(folder, "home/") || under(folder, "guests/")
	if folder != "" && !own && !tx.May(grants.Read, grants.Folder(folder)) {
		want := "read on " + folder
		if areas, err := store.Areas(ctx, tx.Conn); err == nil {
			for _, a := range areas {
				if a.Folder == folder && !a.Archived {
					want = "read on area " + a.Name
				}
			}
		}
		c := answer.AskForGrant(want)
		line = "you hold no Grant to read " + folder + ": "
		if shown > 0 {
			line = "you hold no Grant to read all of " + folder + ", only what is listed: "
		}
		switch hidden {
		case 0:
			line += "nothing is filed here yet, and what is filed here will be closed to you"
		case 1:
			line += words + " here is closed to you"
		default:
			line += words + " here are closed to you"
		}
		return line + " · " + c.String(), &c, true
	}
	if hidden == 0 {
		return "", nil, false
	}
	return words + " under here you hold no Grant to read", nil, true
}

func under(path, folder string) bool { return len(path) >= len(folder) && path[:len(folder)] == folder }
